//! The shared protocol 2 vectors (`fixtures/verdict-v2/vectors.json`) through the built `cic-primitive eval` command: a success must
//! reproduce the Go engine's whole recorded response (without the engine member), a refusal its exit code, error code and side.

use std::io::Write;
use std::process::{Command, Stdio};

#[test]
fn the_shared_protocol_2_vectors() {
    let raw = std::fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/verdict-v2/vectors.json"
    ))
    .expect("vectors");
    let doc: serde_json::Value = serde_json::from_str(&raw).expect("json");
    let cases = doc["cases"].as_array().expect("cases");
    assert!(
        cases.len() >= 40,
        "only {} vectors: an empty corpus trivially passes",
        cases.len()
    );
    for c in cases {
        let name = c["name"].as_str().expect("name");
        let mut child = Command::new(env!("CARGO_BIN_EXE_cic-primitive"))
            .arg("eval")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .expect("spawn");
        child
            .stdin
            .take()
            .expect("stdin")
            .write_all(c["request"].as_str().expect("request").as_bytes())
            .expect("write");
        let out = child.wait_with_output().expect("output");
        let mut got: serde_json::Value =
            serde_json::from_slice(&out.stdout).unwrap_or_else(|e| panic!("{name}: {e}"));
        got.as_object_mut().expect("object").remove("engine");
        let exp = &c["expect"];
        assert_eq!(
            i64::from(out.status.code().expect("exit")),
            exp["exit"].as_i64().expect("exit"),
            "{name}"
        );
        if exp["exit"] == 0 {
            assert_eq!(got, exp["response"], "{name}");
        } else {
            assert_eq!(got["error"]["code"], exp["code"], "{name}");
            assert_eq!(
                got["error"]["side"].as_str().unwrap_or(""),
                exp["side"].as_str().unwrap_or(""),
                "{name}"
            );
        }
    }
}
