package fetch

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	pgperrors "github.com/ProtonMail/go-crypto/openpgp/errors"
)

// hashicorpKeys are HashiCorp's public signing keys, which sign every
// release's SHA256SUMS:
//
//   - C874 011F 0AB4 0511 0D02  1055 3436 5D94 72D7 468F, HashiCorp
//     Security, from https://www.hashicorp.com/.well-known/pgp-key.txt.
//     Signs Consul, Vault, consul-dataplane and newer Envoy builds.
//   - 798A EC65 4E5C 1542 8C8E  42EE AA16 FCBC A621 E701, HashiCorp Package
//     Signing, the key HashiCorp's install docs list. Signs most Envoy
//     builds.
//   - D55C 0D1A C78A 8D81 26CB  631C FC9C A96A CA02 6560, its successor at
//     https://apt.releases.hashicorp.com/gpg.
//
//go:embed hashicorp-keys.asc
var hashicorpKeys []byte

// trustedKeys is what a SHA256SUMS signature must come from.
var trustedKeys = mustKeyring(hashicorpKeys)

func mustKeyring(asc []byte) openpgp.EntityList {
	ks, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(asc))
	if err != nil {
		panic(fmt.Sprintf("fetch: embedded keys: %v", err))
	}
	return ks
}

// verify checks a detached signature (binary or armored) over signed.
func verify(signed, sig []byte) error {
	raw := sig
	if bytes.HasPrefix(bytes.TrimSpace(sig), []byte("-----BEGIN")) {
		blk, err := armor.Decode(bytes.NewReader(sig))
		if err != nil {
			return fmt.Errorf("bad signature: %w", err)
		}
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(blk.Body); err != nil {
			return fmt.Errorf("bad signature: %w", err)
		}
		raw = buf.Bytes()
	}
	_, err := openpgp.CheckDetachedSignature(trustedKeys, bytes.NewReader(signed), bytes.NewReader(raw), nil)
	// An expired key or signature is checked after the signature itself is
	// found good, and is fine here: releases signed before a key expired
	// stay good, and a release key is revoked, not left to expire, if it
	// leaks.
	if err != nil && !errors.Is(err, pgperrors.ErrKeyExpired) && !errors.Is(err, pgperrors.ErrSignatureExpired) {
		return fmt.Errorf("signature not from HashiCorp's release keys: %w", err)
	}
	return nil
}
