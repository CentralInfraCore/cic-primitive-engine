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
        let id = got
            .as_object_mut()
            .expect("object")
            .remove("engine")
            .expect("engine");
        assert_eq!(id["version"], "0.3.0", "{name}");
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

/// A request that names another protocol number is `E_PROTOCOL` (exit 2) and carries no verdict: the command speaks protocol 2 only and
/// never falls back to the legacy evaluation. (The Go program speaks 1 and 2 and refuses the same bytes with another code; see its test.)
#[test]
fn another_protocol_number_is_refused_without_a_verdict() {
    let raw = std::fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/verdict-v2/vectors.json"
    ))
    .expect("vectors");
    let doc: serde_json::Value = serde_json::from_str(&raw).expect("json");
    let good = doc["cases"]
        .as_array()
        .expect("cases")
        .iter()
        .find(|c| c["name"] == "conformant")
        .expect("conformant")["request"]
        .as_str()
        .expect("request")
        .to_string();
    for n in [1, 3] {
        let req = good.replacen("\"protocol\":2", &format!("\"protocol\":{n}"), 1);
        assert_ne!(
            req, good,
            "protocol {n}: the case did not change the request"
        );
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
            .write_all(req.as_bytes())
            .expect("write");
        let out = child.wait_with_output().expect("output");
        let got: serde_json::Value = serde_json::from_slice(&out.stdout).expect("json");
        assert_eq!(out.status.code(), Some(2), "protocol {n}");
        assert_eq!(got["error"]["code"], "E_PROTOCOL", "protocol {n}");
        assert!(
            got.get("verdict").is_none(),
            "protocol {n}: a verdict was returned"
        );
    }
}

/// The size limit of a request is exact: 4 MiB is accepted, one byte more is `E_REQUEST_TOO_LARGE` (exit 3), and a request far beyond it is refused the same way
/// without being read to its end. Mutation of `run` showed that no test sent a request near the limit.
#[test]
fn the_request_size_limit_is_exact() {
    use std::io::Write;
    use std::process::{Command, Stdio};
    const MAX: usize = 4 << 20;
    let raw = std::fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/verdict-v2/vectors.json"
    ))
    .expect("vectors");
    let doc: serde_json::Value = serde_json::from_str(&raw).expect("json");
    let good = doc["cases"]
        .as_array()
        .expect("cases")
        .iter()
        .find(|c| c["name"] == "conformant")
        .expect("conformant")["request"]
        .as_str()
        .expect("request")
        .to_string();
    let run = |size: usize| -> (i32, String) {
        let mut request = good.clone().into_bytes();
        assert!(request.len() < size);
        request.resize(size, b' ');
        let mut child = Command::new(env!("CARGO_BIN_EXE_cic-primitive"))
            .arg("eval")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .expect("spawn");
        let mut stdin = child.stdin.take().expect("stdin");
        // the command stops reading a request that is too large: the write may end in a broken pipe, which is not the point
        let writer = std::thread::spawn(move || {
            let _ = stdin.write_all(&request);
        });
        let out = child.wait_with_output().expect("output");
        writer.join().expect("writer");
        let got: serde_json::Value = serde_json::from_slice(&out.stdout).expect("a response");
        let code = got["error"]["code"].as_str().unwrap_or("").to_string();
        (out.status.code().expect("exit"), code)
    };
    assert_eq!(run(MAX - 1), (0, String::new()), "one byte under the limit");
    assert_eq!(run(MAX), (0, String::new()), "exactly the limit");
    assert_eq!(
        run(MAX + 1),
        (3, "E_REQUEST_TOO_LARGE".to_string()),
        "one byte over the limit"
    );
    assert_eq!(
        run(2 * MAX),
        (3, "E_REQUEST_TOO_LARGE".to_string()),
        "far over the limit"
    );
}

/// The protocol 2 cases of `fixtures/lists/vectors.json` (outcomes written by hand) through the built command.
#[test]
fn the_list_vectors() {
    let raw = std::fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../fixtures/lists/vectors.json"
    ))
    .expect("vectors");
    let doc: serde_json::Value = serde_json::from_str(&raw).expect("json");
    let mut run = 0;
    for c in doc["cases"].as_array().expect("cases") {
        let name = c["name"].as_str().expect("name");
        let request = c["request"].as_str().expect("request");
        if !request.starts_with("{\"protocol\":2,") {
            continue;
        }
        run += 1;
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
            .write_all(request.as_bytes())
            .expect("write");
        let out = child.wait_with_output().expect("output");
        let got: serde_json::Value =
            serde_json::from_slice(&out.stdout).unwrap_or_else(|e| panic!("{name}: {e}"));
        let exp = &c["expect"];
        if exp["code"].is_null() {
            assert_eq!(out.status.code(), Some(0), "{name}");
            assert_eq!(got["verdict"]["object"], exp["object"], "{name}");
            assert_eq!(got["verdict"]["fields"], exp["fields"], "{name}");
        } else {
            assert_eq!(out.status.code(), Some(3), "{name}");
            assert_eq!(got["error"]["code"], exp["code"], "{name}");
            assert_eq!(
                got["error"]["side"].as_str().unwrap_or(""),
                exp["side"].as_str().unwrap_or(""),
                "{name}"
            );
        }
    }
    assert!(run >= 25, "only {run} protocol 2 cases ran");
}
