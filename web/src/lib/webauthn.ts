import type { PasskeyOptionsResponse } from '../api/types';

export interface PasskeyCredentialJson {
  id: string;
  rawId?: string;
  type?: string;
  response?: Record<string, unknown>;
  [key: string]: unknown;
}

function isMockOptions(publicKey: Record<string, unknown>): boolean {
  return publicKey._mock === true;
}

function bufferToBase64Url(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer);
  let binary = '';
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function base64UrlToBuffer(value: string): ArrayBuffer {
  const padded = value.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (value.length % 4)) % 4);
  const binary = atob(padded);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
  return bytes.buffer;
}

function mockCredential(publicKey: Record<string, unknown>): PasskeyCredentialJson {
  const allow = Array.isArray(publicKey.allowCredentials) ? publicKey.allowCredentials : [];
  const first = allow[0] as { id?: unknown } | undefined;
  return {
    id: typeof first?.id === 'string' ? first.id : 'EXAMPLE_PASSKEY_CREDENTIAL',
    rawId: typeof first?.id === 'string' ? first.id : 'EXAMPLE_PASSKEY_CREDENTIAL',
    type: 'public-key',
    response: {
      clientDataJSON: 'EXAMPLE_CLIENT_DATA_JSON',
      authenticatorData: 'EXAMPLE_AUTHENTICATOR_DATA',
      signature: 'EXAMPLE_SIGNATURE',
    },
  };
}

function credentialToJson(credential: PublicKeyCredential): PasskeyCredentialJson {
  const response = credential.response;
  const base: Record<string, unknown> = {};
  if ('clientDataJSON' in response && response.clientDataJSON instanceof ArrayBuffer) {
    base.clientDataJSON = bufferToBase64Url(response.clientDataJSON);
  }
  if ('attestationObject' in response && response.attestationObject instanceof ArrayBuffer) {
    base.attestationObject = bufferToBase64Url(response.attestationObject);
  }
  if ('authenticatorData' in response && response.authenticatorData instanceof ArrayBuffer) {
    base.authenticatorData = bufferToBase64Url(response.authenticatorData);
  }
  if ('signature' in response && response.signature instanceof ArrayBuffer) {
    base.signature = bufferToBase64Url(response.signature);
  }
  if ('userHandle' in response && response.userHandle instanceof ArrayBuffer) {
    base.userHandle = bufferToBase64Url(response.userHandle);
  }
  return {
    id: credential.id,
    rawId: bufferToBase64Url(credential.rawId),
    type: credential.type,
    response: base,
  };
}

/** WebAuthn assertion для входа по passkey (в mock-режиме возвращает фиктивный credential). */
export async function makePasskeyAssertion(options: PasskeyOptionsResponse): Promise<PasskeyCredentialJson> {
  const publicKey = options.publicKey as Record<string, unknown>;
  if (isMockOptions(publicKey)) return mockCredential(publicKey);
  if (typeof navigator === 'undefined' || !navigator.credentials) {
    throw new Error('WebAuthn is not available in this browser');
  }
  const allowCredentials = Array.isArray(publicKey.allowCredentials)
    ? (publicKey.allowCredentials as Array<{ id: string; type?: string }>).map((c) => ({
        id: base64UrlToBuffer(c.id),
        type: 'public-key' as const,
      }))
    : undefined;
  const credential = (await navigator.credentials.get({
    publicKey: {
      challenge: base64UrlToBuffer(String(publicKey.challenge ?? '')),
      rpId: typeof publicKey.rpId === 'string' ? publicKey.rpId : undefined,
      timeout: typeof publicKey.timeout === 'number' ? publicKey.timeout : 60_000,
      userVerification: (publicKey.userVerification as UserVerificationRequirement | undefined) ?? 'preferred',
      allowCredentials,
    },
  })) as PublicKeyCredential | null;
  if (!credential) throw new Error('Passkey assertion cancelled');
  return credentialToJson(credential);
}

/** WebAuthn attestation для добавления passkey. */
export async function makePasskeyAttestation(options: PasskeyOptionsResponse): Promise<PasskeyCredentialJson> {
  const publicKey = options.publicKey as Record<string, unknown>;
  if (isMockOptions(publicKey)) return mockCredential(publicKey);
  if (typeof navigator === 'undefined' || !navigator.credentials) {
    throw new Error('WebAuthn is not available in this browser');
  }
  const rp = (publicKey.rp as { name?: string; id?: string } | undefined) ?? {};
  const user = (publicKey.user as { id: string; name: string; displayName?: string } | undefined) ?? {
    id: '',
    name: '',
  };
  const credential = (await navigator.credentials.create({
    publicKey: {
      challenge: base64UrlToBuffer(String(publicKey.challenge ?? '')),
      rp: { name: rp.name ?? 'Avari Control Plane', id: rp.id },
      user: {
        id: base64UrlToBuffer(user.id),
        name: user.name,
        displayName: user.displayName ?? user.name,
      },
      pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
      timeout: typeof publicKey.timeout === 'number' ? publicKey.timeout : 60_000,
      attestation: (publicKey.attestation as AttestationConveyancePreference | undefined) ?? 'none',
      authenticatorSelection: publicKey.authenticatorSelection as AuthenticatorSelectionCriteria | undefined,
    },
  })) as PublicKeyCredential | null;
  if (!credential) throw new Error('Passkey registration cancelled');
  return credentialToJson(credential);
}
