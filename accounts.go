package iceroot

import "context"

// AccountOptions say where an account sits in a recovery phrase.
type AccountOptions struct {
	// Account is the account number, from 0 to 2^31 - 1.
	Account uint32
	// Index is the address index within the account, from 0 to 2^31 - 1.
	Index uint32
	// Passphrase is the optional BIP39 passphrase. Another passphrase gives unrelated keys.
	Passphrase string
}

// GeneratePhrase makes a new 24-word recovery phrase from 256 bits of the system's randomness.
// Show it to the holder only to write it down; never store it unencrypted.
func (s *SDK) GeneratePhrase(ctx context.Context) (string, error) {
	var out string
	err := s.call(ctx, "phraseGenerate", nil, &out)
	return out, err
}

// CheckPhrase finds what is wrong with phrase as a recovery phrase for keys. No word of the phrase
// is ever repeated in the result.
func (s *SDK) CheckPhrase(ctx context.Context, phrase string) (PhraseCheck, error) {
	var out PhraseCheck
	err := s.call(ctx, "phraseCheck", map[string]any{"phrase": phrase}, &out)
	return out, err
}

// Capabilities lists what the network of p offers.
func (s *SDK) Capabilities(ctx context.Context, p Profile) ([]string, error) {
	var out struct {
		Capabilities []string `json:"capabilities"`
	}
	err := s.call(ctx, "profile", map[string]any{"profile": p}, &out)
	return out.Capabilities, err
}
