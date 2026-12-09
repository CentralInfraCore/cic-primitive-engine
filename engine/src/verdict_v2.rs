//! The protocol 2 verdict artifact and its plan digest projection: the Rust peer of `go/verdict/v2.go` and
//! `go/digestprojection/v2.go`. The identifiers that give the paths and numbers their meaning (path scheme, element identity scheme,
//! numeric profile) sit INSIDE the digested bytes, so a verdict cannot be re-labelled without its digests changing.

use crate::canonical::{digest, to_canonical_json};
use crate::conformance::{FieldVerdict, Observation};
use crate::digest_projection::observation_digest;
use crate::elemid::{Profile, CONTRACT as IDENTITY_SCHEME};
use crate::error::Result;
use crate::materialized::MaterializedObject;
use crate::plan::{aggregate, FieldPlan, ObjectConformance};
use crate::plan_v2::{evaluate_v2, ConformancePlanV2, Refusal, PATH_SCHEME, PLAN_INVALID};
use crate::reader::{Map, Value};
use std::collections::BTreeMap;

/// The verdict document version of protocol 2.
pub const SCHEMA_VERSION: i64 = 4;

/// The identifier of the PoC numeric profile.
pub const PROFILE_ID_POC: &str = "cic-poc-numeric/1";

/// The protocol 2 verdict artifact.
#[derive(Debug, Clone, PartialEq)]
pub struct VerdictV2 {
    /// The object verdict.
    pub object: ObjectConformance,
    /// The field verdicts by canonical path.
    pub fields: BTreeMap<String, FieldVerdict>,
    /// The digest of the plan projection.
    pub conformance_plan_digest: String,
    /// The digest of the observation projection.
    pub observation_digest: String,
}

/// Why a verdict could not be built.
#[derive(Debug, Clone, PartialEq)]
pub enum BuildError {
    /// The plan or the request is refused.
    Refused(Refusal),
    /// The digest functions failed (a non-finite value or a malformed tree).
    Internal(String),
}

/// One field plan entry: path and comparator.
fn field_entry(fp: &FieldPlan) -> Value {
    let mut m = Map::default();
    m.push("path", Value::Str(fp.path.clone()));
    m.push("compare", Value::Str(fp.compare.as_str().to_string()));
    Value::Map(m)
}

/// The digest projection of a protocol 2 plan: the scheme names and the numeric profile, scalars, collections and elements sorted
/// byte-wise by path, and each collection's keys in their DECLARED order with their types.
#[must_use]
pub fn plan_digest_projection_v2(plan: &ConformancePlanV2, profile_id: &str) -> Value {
    let mut scalars: Vec<&FieldPlan> = plan.scalars.iter().collect();
    scalars.sort_by(|a, b| a.path.cmp(&b.path));
    let mut colls: Vec<_> = plan.collections.iter().collect();
    colls.sort_by(|a, b| a.path.cmp(&b.path));
    let collections: Vec<Value> = colls
        .into_iter()
        .map(|c| {
            let keys: Vec<Value> = c
                .keys
                .iter()
                .map(|k| {
                    let mut m = Map::default();
                    m.push("name", Value::Str(k.name.clone()));
                    m.push(
                        "type",
                        Value::Str(
                            match &k.kind {
                                crate::elemid::KeyKind::String => "string",
                                crate::elemid::KeyKind::Integer => "integer",
                                crate::elemid::KeyKind::Other(declared) => declared.as_str(),
                            }
                            .to_string(),
                        ),
                    );
                    Value::Map(m)
                })
                .collect();
            let mut els: Vec<&FieldPlan> = c.elements.iter().collect();
            els.sort_by(|a, b| a.path.cmp(&b.path));
            let mut m = Map::default();
            m.push("path", Value::Str(c.path.clone()));
            m.push("keys", Value::Seq(keys));
            m.push(
                "elements",
                Value::Seq(els.into_iter().map(field_entry).collect()),
            );
            Value::Map(m)
        })
        .collect();
    let mut m = Map::default();
    m.push("path_scheme", Value::Str(PATH_SCHEME.to_string()));
    m.push("identity_scheme", Value::Str(IDENTITY_SCHEME.to_string()));
    m.push("numeric_profile", Value::Str(profile_id.to_string()));
    m.push(
        "scalars",
        Value::Seq(scalars.into_iter().map(field_entry).collect()),
    );
    m.push("collections", Value::Seq(collections));
    Value::Map(m)
}

/// `digest(to_canonical_json(plan_digest_projection_v2))`.
///
/// # Errors
/// The canonicalizer's error.
pub fn conformance_plan_digest_v2(plan: &ConformancePlanV2, profile_id: &str) -> Result<String> {
    Ok(digest(&to_canonical_json(&plan_digest_projection_v2(
        plan, profile_id,
    ))?))
}

/// Evaluates under the protocol 2 plan and builds the verdict in one operation, so the plan digest is that of the plan executed.
///
/// # Errors
/// [`BuildError::Refused`] for a refused plan or request, [`BuildError::Internal`] for a digest failure or an inconsistent result.
pub fn evaluate_and_build_v2(
    intent: &MaterializedObject,
    observed: &MaterializedObject,
    obs: &Observation,
    plan: &ConformancePlanV2,
    profile: Profile,
) -> std::result::Result<VerdictV2, BuildError> {
    if profile != Profile::PoC {
        return Err(BuildError::Refused(Refusal {
            code: PLAN_INVALID,
            side: "",
        }));
    }
    let result = evaluate_v2(intent, observed, obs, plan, profile).map_err(BuildError::Refused)?;
    if result.fields.len() != result.consumed.len()
        || result.fields.keys().ne(result.consumed.keys())
    {
        return Err(BuildError::Internal(
            "classified paths and consumed evidence differ".into(),
        ));
    }
    if aggregate(&result.fields) != result.object {
        return Err(BuildError::Internal(
            "the object verdict does not follow from the fields".into(),
        ));
    }
    let plan_digest = conformance_plan_digest_v2(plan, PROFILE_ID_POC)
        .map_err(|e| BuildError::Internal(e.to_string()))?;
    let obs_digest =
        observation_digest(&result.consumed).map_err(|e| BuildError::Internal(e.to_string()))?;
    Ok(VerdictV2 {
        object: result.object,
        fields: result.fields,
        conformance_plan_digest: plan_digest,
        observation_digest: obs_digest,
    })
}

impl VerdictV2 {
    /// The artifact as a value tree: exactly eight members.
    #[must_use]
    pub fn value(&self) -> Value {
        let mut fields = Map::default();
        for (p, v) in &self.fields {
            fields.push(p.clone(), Value::Str(v.as_str().to_string()));
        }
        let mut m = Map::default();
        m.push("verdict_schema_version", Value::Int(SCHEMA_VERSION));
        m.push("path_scheme", Value::Str(PATH_SCHEME.to_string()));
        m.push("identity_scheme", Value::Str(IDENTITY_SCHEME.to_string()));
        m.push("numeric_profile", Value::Str(PROFILE_ID_POC.to_string()));
        m.push("object", Value::Str(self.object.as_str().to_string()));
        m.push("fields", Value::Map(fields));
        m.push(
            "conformance_plan_digest",
            Value::Str(self.conformance_plan_digest.clone()),
        );
        m.push(
            "observation_digest",
            Value::Str(self.observation_digest.clone()),
        );
        Value::Map(m)
    }

    /// The artifact's canonical bytes (section A).
    ///
    /// # Errors
    /// The canonicalizer's error.
    pub fn canonical_bytes(&self) -> Result<Vec<u8>> {
        to_canonical_json(&self.value())
    }
}
