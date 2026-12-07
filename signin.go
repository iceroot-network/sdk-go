package iceroot

// SignInRequest is what a server puts in a new sign-in message.
type SignInRequest struct {
	// Origin is the website's origin, such as https://validators.example.
	Origin string `json:"origin"`
	// PublicKey is the signer's public key as hex.
	PublicKey string `json:"publicKey"`
	// Nonce is 64 lowercase hex digits from 32 random bytes, used once.
	Nonce string `json:"nonce"`
	// IssuedAt is when the challenge is issued, in Unix seconds.
	IssuedAt int64 `json:"issuedAt"`
	// ExpiresAt is when it lapses, in Unix seconds: at most five minutes after IssuedAt.
	ExpiresAt int64 `json:"expiresAt"`
}

// SignInExpected is what ParseSignIn and VerifySignIn check a message against.
type SignInExpected struct {
	// Origin is the origin of the page that asks, as the browser reports it.
	Origin string `json:"origin,omitempty"`
	// PublicKey is the selected account's public key as hex.
	PublicKey string `json:"publicKey,omitempty"`
	// Address is the selected account's address.
	Address string `json:"address,omitempty"`
}
