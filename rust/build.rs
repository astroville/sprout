//! Generates one `#[test]` per conformance case directory under
//! `../conformance/cases/`, so each case reports independently in `cargo test`.

use std::path::Path;

fn main() {
    let manifest_dir = std::env::var("CARGO_MANIFEST_DIR").expect("CARGO_MANIFEST_DIR");
    let cases_root = Path::new(&manifest_dir).join("../conformance/cases");
    let out_dir = std::env::var("OUT_DIR").expect("OUT_DIR");
    let out_path = Path::new(&out_dir).join("cases.rs");

    // Re-run if the corpus changes.
    println!("cargo:rerun-if-changed={}", cases_root.display());

    let mut cases: Vec<String> = std::fs::read_dir(&cases_root)
        .unwrap_or_else(|e| panic!("read {}: {e}", cases_root.display()))
        .filter_map(|e| e.ok())
        .filter(|e| e.path().is_dir())
        .map(|e| e.file_name().to_string_lossy().into_owned())
        .collect();
    cases.sort();

    assert!(
        !cases.is_empty(),
        "conformance corpus has no cases under {}",
        cases_root.display()
    );

    // SQLite harness: one `#[test]` per case calling `run_case(name)`.
    let mut src = String::new();
    for case in &cases {
        let fn_name = sanitize(case);
        src.push_str(&format!(
            "#[test]\nfn case_{fn_name}() {{\n    run_case({case:?});\n}}\n\n"
        ));
    }
    std::fs::write(&out_path, src).expect("write cases.rs");

    // Live PG/MySQL harnesses: one `#[test]` per case calling `run_one({name})`,
    // so each case reports independently in `cargo test` (18 Postgres + 18 MySQL),
    // mirroring the SQLite harness's per-case granularity.
    let mut live = String::new();
    for case in &cases {
        let fn_name = sanitize(case);
        live.push_str(&format!(
            "#[test]\nfn case_{fn_name}() {{\n    run_one({case:?});\n}}\n\n"
        ));
    }
    let live_path = Path::new(&out_dir).join("live_cases.rs");
    std::fs::write(&live_path, live).expect("write live_cases.rs");
}

/// Turn a case dir name like `01-upsert-insert-update-skip` into a valid ident
/// fragment (`01_upsert_insert_update_skip`).
fn sanitize(name: &str) -> String {
    name.chars()
        .map(|c| if c.is_ascii_alphanumeric() { c } else { '_' })
        .collect()
}
