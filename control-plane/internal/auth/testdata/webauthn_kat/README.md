# WebAuthn known-answer vectors

`webauthn_kat_test.go` uses fixed assertions independent of `internal/testutil`.
The vectors are reproducible outside the test package with fixed fake test keys:

1. Create a temporary virtualenv outside the repository and install the pinned
   reference packages:
   `python3 -m venv .venv`,
   `.venv/bin/pip install webauthn==3.1.0 cryptography==51.0.1 ecdsa==0.19.2 cbor2==6.3.0`.
2. Run `.venv/bin/python generate.py` from this directory.
3. The script deterministically reproduces the ES256 (RFC6979 ECDSA over
   SHA-256 of `authData || SHA-256(clientDataJSON)`) and Ed25519 assertion
   signatures, checks the ES256 signature with `cryptography`, verifies both
   assertions through the independent `webauthn` package's
   `verify_authentication_response`, and prints the constants embedded in the
   Go test.

The fixed keys, challenge, and credential ID are fake test-only values. No
production secrets or network access are required after installing packages.
