# IceRoot SDK for Go

Make keys, sign messages and sign-ins, keep recovery phrases in keystores and check votes for the
IceRoot chain from Go, with an embedded WebAssembly core.

## Status

This SDK is in early development and has no tagged release yet. It speaks the IceRoot chain's own
formats: ML-DSA-65 keys derived from a recovery phrase or a seed, Bech32m addresses (`tice` on a
test network, `ice` on the main network), message signatures and the sign-in message of version
2. Build and sign wallet transactions through the same embedded core. The package provides a
transport for relay requests and a client for waiting on finality. Use `Capabilities` to check
what a profile supports.

## Install

Go 1.26 or later is required. Applications need no cgo, Rust installation or native library.
There is no tagged release yet, so install from the production branch, or pin an exact commit
with `@<commit>`:

```sh
go get github.com/iceroot-network/sdk-go@prod
```

## Quickstart

Derive ten addresses offline from an existing recovery phrase on the chain whose network
description (`network.json`) you have. Set `ICEROOT_PHRASE` from a secure input source and
`ICEROOT_NETWORK` to the path of the description.

```go
package main

import (
	"context"
	"fmt"
	"os"

	sdk "github.com/iceroot-network/sdk-go"
)

func run() (err error) {
	ctx := context.Background()
	phrase := os.Getenv("ICEROOT_PHRASE")
	if phrase == "" {
		return fmt.Errorf("set ICEROOT_PHRASE to an existing recovery phrase")
	}
	network, err := os.ReadFile(os.Getenv("ICEROOT_NETWORK"))
	if err != nil {
		return err
	}
	core, err := sdk.New(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := core.Close(ctx); err == nil {
			err = closeErr
		}
	}()
	chain, err := core.LoadIDChain(ctx, sdk.IDDevnet(), network)
	if err != nil {
		return err
	}
	defer chain.Release(ctx)
	addresses, err := core.IDAddressPool(ctx, chain, phrase, sdk.AccountOptions{}, 10)
	if err != nil {
		return err
	}
	_, err = fmt.Println(addresses)
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

## API tour

### Runtime

`New`, `Close`: an isolated runtime. Calls are serialized and safe from concurrent goroutines;
separate instances allow parallel signing. A cancelled or trapped core call closes its instance.

### Profiles and chains

`NetworkPresets()["devnet"].Profile()` provides the DNS profile for chain 27668 and the `tice`
address prefix. It reaches the relay at `https://api-devnet.iceroot.com/api` and the indexer at
`https://api-devnet.iceroot.com/indexer/api`. The testnet (17668, `tice`) and mainnet (7668,
`ice`) presets have the same layout on `api-testnet.iceroot.com` and `api-mainnet.iceroot.com`
and report `InvalidProfile` until launch.

`IDDevnet`, `NewIDDevnet`: the profile of a local or private devnet in the chain's formats, with
its relays and, when given, its indexer and the chain id and genesis hash it pins.
`SDK.LoadIDChain` reads a network description (`network.json`) strictly and checks it against the
profile: a chain that is not the one the profile pins is `ChainMismatch`, a malformed description
is `InvalidNetwork`. `IDChain` gives the network's name, chain id, genesis hash and address prefix;
release it when done. `Capabilities` lists what a profile's network offers.

### Recovery phrases and accounts

`GeneratePhrase`, `CheckPhrase`, `IDAccountFromPhrase`, `IDAccountFromPhraseBytes`,
`IDAccountFromSeed`, `IDAddressPool`: new accounts come from 24-word phrases; imports accept 18,
21 or 24 words. An account at `AccountOptions{Account, Index, Passphrase}` has the path
`m/44'/1'/account'/0'/index'`; validator, second and multisig member keys come from a 32-byte
seed. The key stays in the module: Go receives the address, the public key and the path, and signs
through the `IDAccount`. Release each `IDAccount` when finished; the secret key is wiped.
`IDAccountFromPhraseBytes` and `IDAccountFromSeed` take the secret as a byte slice and wipe it.

### Keystores

`EncryptKeystore`, `IDAccountFromKeystore`, `ChangeKeystorePassword`, `ReencryptKeystore`,
`InspectKeystore`, `ArmorKeystore`, `DearmorKeystore`: the shared encrypted recovery format.
`IDAccountFromKeystore` opens a keystore to the `IDAccount` at an account and index of the phrase
it holds, inside the module: neither the phrase nor the seed reaches Go, and there is no call that
returns the phrase of a keystore. It takes the password as a slice and wipes it, and refuses a
keystore that holds no phrase (`UnsupportedPayload`) and a wrong password
(`WrongPasswordOrCorrupt`) without making an account.
`IDAccountFromKeystore`, `ChangeKeystorePassword` and `ReencryptKeystore` take a final
`maxMemoryKib uint32`: the most key-derivation memory, in KiB, a keystore from an untrusted source
may ask for. A password change or re-encryption applies it to the stored keystore's parameters and
to the new ones, and opening applies it to the keystore's, and any of them asking for more is
refused with `ParamsOutOfRange` before any key derivation. The core keeps the
ceiling in the format's range: under 19,456 KiB it counts as 19,456, so 0 is the tightest ceiling
rather than none, and over 524,288 KiB it counts as 524,288, the format's own ceiling and the
TypeScript SDK's default.

### Messages and sign-in

`IDAccount.SignMessage`, `IDChain.VerifyMessage`, `IDChain.BuildSignIn`, `IDChain.ParseSignIn`,
`IDChain.VerifySignIn`, `IDAccount.SignSignIn`: ML-DSA-65 over the off-chain message tag, the
chain id, the genesis hash and the SHA-256 of the text, so a message signature is bound to one
chain and can never pass as a transaction's. A message is UTF-8 text. `SignMessage` is the plain
path and refuses, with `InvalidArgument`, an ownership proof's or an account link's text and any
text that parses as a sign-in message, of version 1 or version 2, whatever its origin, account,
network or time. The sign-in message of version 2 names the chain's network and the algorithm and
carries the full public key and a Bech32m address. A website's server builds it; the wallet signs
it with `SignSignIn`, which first checks the page's origin, the key's own public key and address,
the network's name and the times, and refuses with `InvalidSignIn` and a reason (`details.reason`:
`format`, `field`, `origin`, `network`, `identity`, `mismatch` or `expired`); the server checks the
message again and verifies the signature with `VerifySignIn`. `ParseSignIn` and `VerifySignIn`
require every field of the expected values (`Origin`, `PublicKey` and `Address`) and refuse an
empty one with `InvalidArgument` before any check.

### Wallet transactions

| Method on `IDChain` | Operation |
| --- | --- |
| `DraftTransfer` | Send ROOT to 1 to 256 recipients. |
| `DraftAssetTransfer` | Send an asset to 1 to 256 recipients. The fee is in ROOT. |
| `DraftBurn` | Burn ROOT. |
| `DraftVote` | Set validator vote weights in basis points or withdraw a vote with an empty list. |
| `DraftNameRegister` | Register a name. |
| `DraftNameAuthorization` | Grant a claimant permission to claim a name. |
| `DraftNameClaim` | Claim a name with the holder's signed permission. |

Transfer and burn amounts are decimal strings in base units. Review an `IDDraft.Preview` before
calling `Sign` with the selected members' `IDAccount` handles. `Attach` accepts separately
collected witness entries. The signed transaction's `Bytes` are ready to submit through the
relay transport. Release each draft after use.

Review the preview from `DraftNameAuthorization` and call `SignNameAuthorization` with the
holder's SDK keys. Send the returned fields to the claimant, who passes them to `DraftNameClaim`
with the holder's current nonce and the next block height. The claimant uses a fresh account
and signs the claim through the SDK.

Supply the relay's configuration in `IDDraftOptions` to read the current name and asset rules
and check the chain. Supply the same relay's network fees answer to use the next block's fees.
Offline drafts default to the first milestone. Set `Assets` for an offline draft on a chain
where the asset release is active.

### Votes

`Vote`: `select`, `evaluate`, `check`, `validate`, `split`, `voter`, `validateSnapshot`, using
the shared JSON schemas in the [Rust binding documentation](https://github.com/iceroot-network/sdk-rust/tree/prod/crates/iceroot-sdk-bindings).
Each reason's `text` is a sentence for the review screen. A validator's declared names appear in
it in quotes, written as Rust writes a string literal (control, invisible and direction
characters, every space but the ASCII space, quotes and backslashes escaped), with every space of
a run of two or more ASCII spaces written `\u{20}`. Show it on one line, or indent its
continuation.

### Transport

`SDK.NewTransport`, `Transport.Send`, `DecodeJSON`: sends a prepared request (`NodeRequest`) to
the profile's relays and returns the answer (`NodeResponse`), keeping the bounds the Rust and
TypeScript clients keep. See [transport](docs/transport.md). See [runtime and secret
handling](docs/memory.md) for memory limits, wiping and byte-based secret inputs.

### Finality

`IDChain.WaitFinal` waits until a transaction is final on a network that enforces finality, through a
`Transport`; `SDK.FinalityCapabilities` reads the `finality` capability from a relay's
`/finality/configuration` answer. A network that does not enforce finality ends the wait with
`FinalityNotEnforced`, never as final. See [waiting for finality](docs/transport.md#waiting-for-finality).

## Custodian example

`examples/custodian` derives an address pool for a chain from its network description without
contacting a node, signs a message with the key at one address in an isolated runtime, and checks
the signature in a second runtime that holds no key:

```sh
# Set ICEROOT_PHRASE from a secure input source, then:
go run ./examples/custodian -network network.json -count 10
go run ./examples/custodian -network network.json -index 2 -sign "withdrawal approval 7"
```

A real custodian supplies its own approval and secret-loading policy around this flow. The example
never prints its phrase or private key.

## Documentation

- [IceRoot documentation](https://docs.iceroot.com)
- [Rust SDK](https://github.com/iceroot-network/sdk-rust/tree/prod)
- [TypeScript SDK](https://github.com/iceroot-network/sdk-typescript/tree/prod)
- [Development](docs/development.md)
- [Measurements](docs/measurements.md)

## Security

Follow the [security policy](https://github.com/iceroot-network/.github/blob/prod/SECURITY.md)
to report a vulnerability. Do not report vulnerabilities in public issues.

## Contributing

Read the [contributing guide](https://github.com/iceroot-network/.github/blob/prod/CONTRIBUTING.md).
Open pull requests against `dev`.

## Licence

Licensed under [Apache-2.0](LICENSE). See [NOTICE](NOTICE) for the full Heartwood Core notice and its Solar Core credit.
