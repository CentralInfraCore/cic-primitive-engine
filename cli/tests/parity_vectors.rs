//! The shared parity vectors (`fixtures/parity/vectors.json`) through the built `cic-primitive eval` command: requests the Go and the
//! Rust command answer the same way. A refusal is compared by exit code, error code and side, a success by the whole response
//! (without the engine member). The Go command reads the same file (`go/evalcli/parity_vectors_test.go`).

use std::io::Write;
use std::process::{Command, Stdio};

#[test]
fn the_shared_parity_vectors() {
    let raw = std::fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/parity/vectors.json"
    ))
    .expect("vectors");
    let doc: serde_json::Value = serde_json::from_str(&raw).expect("json");
    let cases = doc["cases"].as_array().expect("cases");
    assert!(
        cases.len() >= 20,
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
        let exp = &c["expect"];
        assert_eq!(
            i64::from(out.status.code().expect("exit")),
            exp["exit"].as_i64().expect("exit"),
            "{name}: {got}"
        );
        if exp["exit"] == 0 {
            got.as_object_mut().expect("object").remove("engine");
            assert_eq!(got, exp["response"], "{name}");
        } else {
            assert_eq!(got["error"]["code"], exp["code"], "{name}: {got}");
            assert_eq!(
                got["error"]["side"].as_str().unwrap_or(""),
                exp["side"].as_str().unwrap_or(""),
                "{name}"
            );
        }
    }
}
