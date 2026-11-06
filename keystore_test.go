package iceroot

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
)

// TestKeystoreMemoryCeiling checks that a password change and a re-encryption refuse a stored
// keystore, or new parameters, that ask for more memory than the caller's ceiling, and that the
// caller's own ceiling reaches the core: parameters above the format's floor are accepted at a
// ceiling that admits them, and a ceiling of 0 is the floor, not the absence of one.
func TestKeystoreMemoryCeiling(t *testing.T) {
	s := testSDK(t)
	ctx := context.Background()
	const floor, above uint32 = 19456, 20480
	stored := map[uint32][]byte{}
	for _, kib := range []uint32{floor, above} {
		keystore, err := s.EncryptKeystore(ctx, []byte(phrase), []byte("password"), KeystoreParams{MemoryKib: kib, Iterations: 2, Parallelism: 1})
		if err != nil {
			t.Fatal(err)
		}
		stored[kib] = keystore
	}
	for _, tc := range []struct {
		name      string
		storedKib uint32
		newKib    uint32
		maxKib    uint32
		refused   bool
	}{
		{"both above the ceiling", above, above, floor, true},
		{"stored above the ceiling", above, floor, floor, true},
		{"new above the ceiling", floor, above, floor, true},
		{"a ceiling of 0 is the floor", floor, above, 0, true},
		{"at the ceiling", above, above, above, false},
		{"under the ceiling", floor, floor, above, false},
	} {
		params := KeystoreParams{MemoryKib: tc.newKib, Iterations: 2, Parallelism: 1}
		for _, function := range []string{"ChangeKeystorePassword", "ReencryptKeystore"} {
			t.Run(tc.name+"/"+function, func(t *testing.T) {
				var changed []byte
				var err error
				if function == "ChangeKeystorePassword" {
					changed, err = s.ChangeKeystorePassword(ctx, stored[tc.storedKib], []byte("password"), []byte("new password"), params, tc.maxKib)
				} else {
					changed, err = s.ReencryptKeystore(ctx, stored[tc.storedKib], []byte("password"), params, tc.maxKib)
				}
				if tc.refused {
					var e *Error
					if !errors.As(err, &e) || e.Code != "ParamsOutOfRange" {
						t.Fatalf("want ParamsOutOfRange, got %v", err)
					}
					var details struct {
						Param   string `json:"param"`
						Value   uint32 `json:"value"`
						Maximum uint32 `json:"maximum"`
					}
					if err := json.Unmarshal(e.Details, &details); err != nil {
						t.Fatal(err)
					}
					if details.Param != "memory" || details.Value != above || details.Maximum != floor {
						t.Fatalf("want memory %d over a ceiling of %d, got %s", above, floor, e.Details)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				header, err := s.InspectKeystore(ctx, changed)
				if err != nil {
					t.Fatal(err)
				}
				var written KeystoreParams
				if err := json.Unmarshal(header, &written); err != nil {
					t.Fatal(err)
				}
				if written != params {
					t.Fatalf("want %+v written, got %+v", params, written)
				}
			})
		}
	}
}

// TestIDAccountFromKeystore opens keystores the module wrote to the account of the phrase they
// hold: the same account as the phrase gives, a refusal for a wrong password, a ceiling lower than
// the keystore asks for or a path that cannot be derived, and no account taken by a refusal.
func TestIDAccountFromKeystore(t *testing.T) {
	s := testSDK(t)
	ctx := context.Background()
	chain := testChain(t, s)
	params := KeystoreParams{MemoryKib: 19456, Iterations: 2, Parallelism: 1}
	phraseBytes, password := []byte(phrase), []byte("keystore password")
	stored, err := s.EncryptKeystore(ctx, phraseBytes, password, params)
	if err != nil {
		t.Fatal(err)
	}
	options := AccountOptions{Account: 1, Index: 3, Passphrase: "a bip39 passphrase"}
	direct, err := s.IDAccountFromPhrase(ctx, chain, phrase, options)
	if err != nil {
		t.Fatal(err)
	}
	wrong := []byte("wrong password")
	if _, err = s.IDAccountFromKeystore(ctx, chain, stored, wrong, options, 65536); errorCode(err) != "WrongPasswordOrCorrupt" {
		t.Fatal("wrong password:", err)
	}
	if !bytes.Equal(wrong, make([]byte, len(wrong))) {
		t.Fatal("password not wiped on refusal")
	}
	given := []byte("keystore password")
	opened, err := s.IDAccountFromKeystore(ctx, chain, stored, given, options, 65536)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(given, make([]byte, len(given))) {
		t.Fatal("password not wiped")
	}
	if opened.Address != direct.Address || opened.PublicKey != direct.PublicKey || opened.Path != direct.Path || opened.Path == "" {
		t.Fatal("keystore derived another account:", opened, direct)
	}
	// The refusal took no account: the key handles are consecutive.
	if opened.handle != direct.handle+1 {
		t.Fatalf("handles %d and %d: a refusal took one", direct.handle, opened.handle)
	}
	// The same keystore with another account number is another account.
	other, err := s.IDAccountFromKeystore(ctx, chain, stored, []byte("keystore password"), AccountOptions{Account: 2, Index: 3, Passphrase: "a bip39 passphrase"}, 65536)
	if err != nil || other.Address == opened.Address {
		t.Fatal("another account number gave the same account", err)
	}
	// The key signs through the module, and is gone once released.
	message := []byte("a message for the keystore account")
	signature, err := opened.SignMessage(ctx, chain, message)
	if err != nil || signature.PublicKey != opened.PublicKey {
		t.Fatal(signature, err)
	}
	if ok, err := chain.VerifyMessage(ctx, message, signature); err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, account := range []*IDAccount{opened, other, direct} {
		if err = account.Release(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = opened.SignMessage(ctx, chain, message); errorCode(err) != "KeyReleased" {
		t.Fatal("released account signed:", err)
	}
	// A ceiling under the memory the keystore asks for refuses it before any key derivation.
	above, err := s.EncryptKeystore(ctx, []byte(phrase), []byte("password"), KeystoreParams{MemoryKib: 20480, Iterations: 2, Parallelism: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.IDAccountFromKeystore(ctx, chain, above, []byte("password"), AccountOptions{}, 19456); errorCode(err) != "ParamsOutOfRange" {
		t.Fatal("ceiling:", err)
	}
	// An account that cannot be derived is refused before the keystore is opened: the wrong
	// password is not what the refusal names.
	if _, err = s.IDAccountFromKeystore(ctx, chain, stored, []byte("wrong password"), AccountOptions{Account: 1 << 31}, 65536); errorCode(err) != "InvalidPath" {
		t.Fatal("path:", err)
	}
}

// TestIDAccountFromKeystoreAfterPasswordChanges opens the keystores a password change and a
// re-encryption make, with the new password only.
func TestIDAccountFromKeystoreAfterPasswordChanges(t *testing.T) {
	s := testSDK(t)
	ctx := context.Background()
	chain := testChain(t, s)
	params := KeystoreParams{MemoryKib: 19456, Iterations: 3, Parallelism: 1}
	stored, err := s.EncryptKeystore(ctx, []byte(phrase), []byte("keystore password"), KeystoreParams{MemoryKib: 19456, Iterations: 2, Parallelism: 1})
	if err != nil {
		t.Fatal(err)
	}
	direct, err := s.IDAccountFromPhrase(ctx, chain, phrase, AccountOptions{})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := s.ChangeKeystorePassword(ctx, stored, []byte("keystore password"), []byte("new password"), params, 65536)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.IDAccountFromKeystore(ctx, chain, changed, []byte("keystore password"), AccountOptions{}, 65536); errorCode(err) != "WrongPasswordOrCorrupt" {
		t.Fatal("old password opened the changed keystore:", err)
	}
	again, err := s.ReencryptKeystore(ctx, changed, []byte("new password"), params, 65536)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := s.IDAccountFromKeystore(ctx, chain, again, []byte("new password"), AccountOptions{}, 65536)
	if err != nil || reopened.Address != direct.Address {
		t.Fatal("re-encrypted keystore opened another account", err)
	}
	_ = reopened.Release(ctx)
	_ = direct.Release(ctx)
}

// probePhrase is the 24-word phrase of the 32 bytes of sha256("a keystore entropy probe"), written
// out so that the test can look for the entropy it holds.
const probePhrase = "plastic smoke suit upset whale genre glare sort average pet dinner manual lizard spare flip bonus deny miss volcano present weapon surge margin deputy"

// accountSeed is what the module derives, worked out with the standard library: the BIP39 seed of
// the phrase and the 32-byte seed of the account at m/44'/coin'/account'/0'/index' (the master
// node is HMAC-SHA512 keyed with "ML-DSA-65 seed", and each step is hardened).
func accountSeed(t *testing.T, phrase, passphrase string, coin, account, index uint32) (bip39Seed, seed []byte) {
	t.Helper()
	bip39Seed, err := pbkdf2.Key(sha512.New, phrase, []byte("mnemonic"+passphrase), 2048, 64)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha512.New, []byte("ML-DSA-65 seed"))
	mac.Write(bip39Seed)
	node := mac.Sum(nil)
	for _, step := range []uint32{44, coin, account, 0, index} {
		mac = hmac.New(sha512.New, node[32:])
		mac.Write([]byte{0})
		mac.Write(node[:32])
		mac.Write(binary.BigEndian.AppendUint32(nil, step|1<<31))
		node = mac.Sum(nil)
	}
	return bip39Seed, node[:32]
}

// After a keystore is opened to an account and the account is released, the module's memory holds
// no copy of the phrase, its entropy, the password, the passphrase, the BIP39 seed or the account's
// seed. While the account is live the seed is there, which shows that the search can see it.
func TestKeystoreAccountLeavesNoPhraseOrSeed(t *testing.T) {
	s := testSDK(t)
	ctx := context.Background()
	chain := testChain(t, s)
	entropy := sha256.Sum256([]byte("a keystore entropy probe"))
	password := "a keystore password that must not stay in module memory"
	passphrase := "a bip39 passphrase that must not stay either"
	stored, err := s.EncryptKeystore(ctx, []byte(probePhrase), []byte(password), KeystoreParams{MemoryKib: 19456, Iterations: 2, Parallelism: 1})
	if err != nil {
		t.Fatal(err)
	}
	bip39Seed, seed := accountSeed(t, probePhrase, passphrase, 1, 0, 2)
	a, err := s.IDAccountFromKeystore(ctx, chain, stored, []byte(password), AccountOptions{Index: 2, Passphrase: passphrase}, 65536)
	if err != nil {
		t.Fatal(err)
	}
	memory, ok := s.module.Memory().Read(0, s.module.Memory().Size())
	if !ok {
		t.Fatal("no memory")
	}
	if !bytes.Contains(memory, seed) {
		t.Fatal("the live account's seed was not found: the search cannot see it")
	}
	if err = a.Release(ctx); err != nil {
		t.Fatal(err)
	}
	memory, ok = s.module.Memory().Read(0, s.module.Memory().Size())
	if !ok {
		t.Fatal("no memory")
	}
	for name, secret := range map[string][]byte{
		"phrase": []byte(probePhrase), "entropy": entropy[:], "password": []byte(password), "passphrase": []byte(passphrase),
		"BIP39 seed": bip39Seed, "account seed": seed,
	} {
		for form, needle := range map[string][]byte{"raw": secret, "hex": []byte(hex.EncodeToString(secret))} {
			if bytes.Contains(memory, needle) {
				t.Fatalf("the %s remained in module memory (%s) after the account was released", name, form)
			}
		}
	}
}
