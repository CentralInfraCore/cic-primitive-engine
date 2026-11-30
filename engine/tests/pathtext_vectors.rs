//! The lexical vectors of the Forms path corpus (`fixtures/paths/lexical-vectors.json`): the Rust peer of `go/pathtext`'s test.

use cic_primitive_engine::pathtext::{format, parse, Comp, CompValue, Seg};

fn segs_of(j: &serde_json::Value) -> Vec<Seg> {
    j.as_array()
        .expect("segments")
        .iter()
        .map(|s| {
            if let Some(f) = s.get("field") {
                return Seg::Field(f.as_str().expect("field").to_string());
            }
            Seg::Item(
                s["item"]
                    .as_array()
                    .expect("item")
                    .iter()
                    .map(|c| {
                        let v = &c["key"]["value"];
                        let value = match c["key"]["type"].as_str().expect("type") {
                            "string" => CompValue::Str(v.as_str().expect("str").to_string()),
                            "integer" => v
                                .as_i64()
                                .map_or_else(|| CompValue::IntText(v.to_string()), CompValue::Int),
                            other => CompValue::Unsupported(other.to_string()),
                        };
                        Comp {
                            name: c["name"].as_str().expect("name").to_string(),
                            value,
                        }
                    })
                    .collect(),
            )
        })
        .collect()
}

#[test]
fn the_forms_lexical_vectors() {
    let raw = std::fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/paths/lexical-vectors.json"
    ))
    .expect("vectors");
    let doc: serde_json::Value = serde_json::from_str(&raw).expect("json");
    let cases = doc["cases"].as_array().expect("cases");
    assert!(
        cases.len() >= 60,
        "only {} vectors: an empty corpus trivially passes",
        cases.len()
    );
    let (mut parsed, mut formatted) = (0, 0);
    for c in cases {
        let id = c["id"].as_str().expect("id");
        let negative = c["polarity"] == "negative";
        if c["kind"] == "path_parse" {
            let text = c["path"].as_str().expect("path");
            match parse(text) {
                Ok(segs) => {
                    assert!(!negative, "{id}: {text:?} was accepted");
                    assert_eq!(segs, segs_of(&c["expect"]["segments"]), "{id}");
                    assert_eq!(
                        format(&segs).as_deref(),
                        Ok(text),
                        "{id}: format(parse(t)) != t"
                    );
                }
                Err(e) => {
                    assert!(negative, "{id}: {text:?} refused with {e:?}");
                    assert_eq!(e.code, c["expect"]["code"].as_str().expect("code"), "{id}");
                    assert_eq!(
                        e.offset,
                        c["expect"]["offset"].as_u64().map(|n| n as usize),
                        "{id}"
                    );
                }
            }
            parsed += 1;
        } else {
            let segs = segs_of(&c["segments"]);
            match format(&segs) {
                Ok(text) => {
                    assert!(!negative, "{id}: formatted");
                    assert_eq!(text, c["expect"]["text"].as_str().expect("text"), "{id}");
                }
                Err(e) => {
                    assert!(negative, "{id}: refused with {e:?}");
                    assert_eq!(e.code, c["expect"]["code"].as_str().expect("code"), "{id}");
                }
            }
            formatted += 1;
        }
    }
    assert!(
        parsed >= 57 && formatted >= 9,
        "parsed {parsed}, formatted {formatted}: fewer than the corpus has"
    );
}

#[test]
fn strictness_beyond_the_corpus() {
    for bad in [
        " $.a",
        "$.a[{k=\"v\"}",
        "$.a[{k=\"v\"}]x",
        "$.a[{k=\"\\U0041\"}]",
        "$.a[{k=-}]",
        "$.a[{k=+}]",
        "$[0]",
    ] {
        assert!(parse(bad).is_err(), "{bad:?} was accepted");
    }
    let segs = parse("$.tags[{key=\"env\"}].value").expect("parse");
    assert_eq!(segs.len(), 3);
    assert_eq!(format(&segs).as_deref(), Ok("$.tags[{key=\"env\"}].value"));
    assert!(format(&[Seg::Item(vec![])]).is_err());
}
