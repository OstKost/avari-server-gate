#!/usr/bin/env python3
"""Reproduce the fixed WebAuthn known-answer vectors in webauthn_kat_test.go.

Requires (test-only, pinned reference environment):
  python3 -m venv .venv
  .venv/bin/pip install webauthn==3.1.0 cryptography==51.0.1 ecdsa==0.19.2 cbor2==6.3.0
  .venv/bin/python generate.py

The script uses fixed fake test keys, deterministic ES256 RFC6979 signing over
SHA-256(authData || SHA-256(clientDataJSON)), and deterministic Ed25519 signing
over authData || SHA-256(clientDataJSON). It verifies both assertions through
the independent Python `webauthn` reference library (verify_authentication_response)
and prints the exact constants embedded in the Go test. No production secrets
or network access are involved.
"""
import base64
import hashlib
import json
import struct

import cbor2
import ecdsa
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec, ed25519, utils
from webauthn import verify_authentication_response

B64 = lambda b: base64.urlsafe_b64encode(b).rstrip(b"=").decode()
RP_ID = "cp.avari.dev"
ORIGIN = "https://cp.avari.dev"
CHALLENGE_BYTES = bytes(range(32))
CHALLENGE = B64(CHALLENGE_BYTES)
CRED_ID = bytes.fromhex("00112233445566778899aabbccddeeff")
SIGN_COUNT = 7

# Fixed fake test-only values, not production keys.
ES256_D = 0x0102030405060708090A0B0C0D0E0F101112131415161718191A1B1C1D1E1F20
ED25519_SEED = bytes(range(1, 33))

AUTH_DATA = hashlib.sha256(RP_ID.encode()).digest() + bytes([0x01]) + struct.pack(">I", SIGN_COUNT)
CLIENT_DATA = json.dumps(
    {
        "type": "webauthn.get",
        "challenge": CHALLENGE,
        "origin": ORIGIN,
        "crossOrigin": False,
    },
    separators=(",", ":"),
).encode()
SIGNED_MESSAGE = AUTH_DATA + hashlib.sha256(CLIENT_DATA).digest()
DIGEST = hashlib.sha256(SIGNED_MESSAGE).digest()

# ES256: RFC6979 deterministic ECDSA over SHA-256(SIGNED_MESSAGE), ASN.1 DER.
es_sk = ecdsa.SigningKey.from_secret_exponent(
    ES256_D, curve=ecdsa.NIST256p, hashfunc=hashlib.sha256
)
es_vk = es_sk.get_verifying_key()
es_x, es_y = es_vk.to_string()[:32], es_vk.to_string()[32:]
ES256_SIG = es_sk.sign_digest_deterministic(
    DIGEST, hashfunc=hashlib.sha256, sigencode=ecdsa.util.sigencode_der
)
COSE_ES256 = cbor2.dumps({1: 2, 3: -7, -1: 1, -2: es_x, -3: es_y}, canonical=True)

# Independent cryptography ECDSA check of the same DER signature.
ec.EllipticCurvePublicNumbers(
    int.from_bytes(es_x, "big"), int.from_bytes(es_y, "big"), ec.SECP256R1()
).public_key().verify(ES256_SIG, DIGEST, ec.ECDSA(utils.Prehashed(hashes.SHA256())))

# EdDSA: deterministic Ed25519 over SIGNED_MESSAGE (no prehash).
ed_sk = ed25519.Ed25519PrivateKey.from_private_bytes(ED25519_SEED)
ed_pub = ed_sk.public_key().public_bytes(
    serialization.Encoding.Raw, serialization.PublicFormat.Raw
)
EDDSA_SIG = ed_sk.sign(SIGNED_MESSAGE)
COSE_EDDSA = cbor2.dumps({1: 1, 3: -8, -1: 6, -2: ed_pub}, canonical=True)


def assertion(signature: bytes) -> dict:
    return {
        "id": B64(CRED_ID),
        "rawId": B64(CRED_ID),
        "type": "public-key",
        "response": {
            "clientDataJSON": B64(CLIENT_DATA),
            "authenticatorData": B64(AUTH_DATA),
            "signature": B64(signature),
        },
    }


for name, cose, signature in (
    ("ES256", COSE_ES256, ES256_SIG),
    ("EdDSA", COSE_EDDSA, EDDSA_SIG),
):
    verified = verify_authentication_response(
        credential=assertion(signature),
        expected_challenge=CHALLENGE_BYTES,
        expected_rp_id=RP_ID,
        expected_origin=ORIGIN,
        credential_public_key=cose,
        credential_current_sign_count=SIGN_COUNT - 1,
    )
    assert verified.new_sign_count == SIGN_COUNT

assert B64(ES256_SIG) == "MEUCIQD9wZOb_l-fYK-YBB-ERjOMvml4Qa-_hcK5KpJSHi0tKwIgSTw6XYZiF47zNC-52mvi0HMxgPSZkQ7DNqd4BxJgvv4"
assert B64(EDDSA_SIG) == "JJ11Cy0Wfq2MA0H7rE3CIsV6bvRH-wAHVUC3nVzV4mTtH_AaHLneloPW4qVXCDZjmJaMLmB284f2gBmCuFxjCg"
assert B64(COSE_ES256) == "pQECAyYgASFYIFFcPW6545a5BNP-yn9U_c0MwemXvzddylFa0KbDtANfIlggRTa-OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q"
assert B64(COSE_EDDSA) == "pAEBAycgBiFYIHm1Vi6P5lT5QHixEuipi6eQH4U65pW-1-DjkQutBJZk"

print(
    json.dumps(
        {
            "rp_id": RP_ID,
            "origin": ORIGIN,
            "challenge": CHALLENGE,
            "credential_id": B64(CRED_ID),
            "client_data_json": B64(CLIENT_DATA),
            "authenticator_data": B64(AUTH_DATA),
            "sign_count": SIGN_COUNT,
            "cose_es256": B64(COSE_ES256),
            "signature_es256": B64(ES256_SIG),
            "cose_eddsa": B64(COSE_EDDSA),
            "signature_eddsa": B64(EDDSA_SIG),
        },
        indent=2,
    )
)
