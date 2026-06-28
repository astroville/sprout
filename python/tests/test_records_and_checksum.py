"""Unit tests for record_key serialization (§11) and the checksum (§12)."""

from __future__ import annotations

from sprout.loader import checksum, derive_name
from sprout.records import record_key


def test_record_key_single() -> None:
    assert record_key({"code": "electronics"}) == '{"code":"electronics"}'


def test_record_key_composite_declaration_order_not_sorted() -> None:
    # Declaration order [tenant_id, code], NOT alphabetical (§11.2).
    assert (
        record_key({"tenant_id": "acme", "code": "x"})
        == '{"tenant_id":"acme","code":"x"}'
    )


def test_record_key_no_insignificant_whitespace() -> None:
    rk = record_key({"a": "1", "b": "2"})
    assert " " not in rk


def test_record_key_numeric_value_json_form() -> None:
    assert record_key({"id": 7}) == '{"id":7}'


def test_checksum_lf_normalizes_crlf_and_cr() -> None:
    # CRLF, lone CR, and LF all normalize to the same digest (§12).
    lf = b"seed:\n  a: 1\n"
    crlf = b"seed:\r\n  a: 1\r\n"
    cr = b"seed:\r  a: 1\r"
    assert checksum(lf) == checksum(crlf) == checksum(cr)


def test_checksum_is_lowercase_hex_32() -> None:
    s = checksum(b"hello\n")
    assert len(s) == 32
    assert all(c in "0123456789abcdef" for c in s)


def test_checksum_sensitive_to_content() -> None:
    assert checksum(b"a\n") != checksum(b"b\n")


def test_derive_name_strips_yaml_extensions() -> None:
    assert derive_name("V01_seed.yaml") == "V01_seed"
    assert derive_name("V01_seed.yml") == "V01_seed"
    assert derive_name("seeds.list") == "seeds.list"  # only .yaml/.yml stripped
