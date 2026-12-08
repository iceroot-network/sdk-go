# IceRoot SDK for Go

Pure-Go SDK for **IceRoot**, a post-quantum Layer 1 blockchain for digital asset continuity using **ML-DSA-65 (FIPS 204)** signatures, **Bech32m** (`ice` / `tice`) addresses, **QDPoS** validator voting, and **Seedbed** fixed-supply native assets.

Derive keys, build and sign wallet transactions, sign messages and v2 sign-in payloads, encrypt recovery phrases in keystores, evaluate votes, and wait on BFT finality from Go using an embedded WebAssembly core (`wazero`), with **no cgo, Rust toolchain, or native libraries** required at runtime.

[Website](https://iceroot.com) · [Docs](https://docs.iceroot.com) · [Explorer](https://scan.iceroot.com) · [Downloads](https://iceroot.com/downloads) · [Whitepaper](https://docs.iceroot.com/reference/whitepaper/) · [Telegram](https://t.me/monolabs_org) · [Support](https://iceroot.com/support)

**Guides:** [SDK docs](https://docs.iceroot.com/developers/sdk/) · [Transport & finality](docs/transport.md) · [Memory & secret handling](docs/memory.md) · [Development](docs/development.md) · [Measurements](docs/measurements.md)

> **Status:** Active pre-1.0 Go SDK (install from `prod` or pin a commit). Speaks the IceRoot chain's native formats: ML-DSA-65 keys derived from a recovery phrase or 32-byte seed, Bech32m addresses (`tice` on test networks, `ice` on mainnet), v2 sign-in messages, wallet transactions, relay transport, and finality polling. Heartwood Core `v0.1.0-testnet.1` and `https://api-testnet.iceroot.com/api` (`chain_id: 17668`, `genesis_hash: 355df584875be7a1f2d5c581afc3e6cb161e70fc9ea114922336139c16a9f454`) are live at height 1 ahead of public testnet block production on Friday, 11 December 2026 at 18:00 UTC and connectable via custom profile parameters (`NewIDDevnet`); mainnet remains inactive until launch. Use `Capabilities` to inspect what a profile supports.

---

## Install

Requires **Go 1.26 or later**. No cgo, Rust installation, or native shared library is needed. Install from `prod` (or pin a commit with `@<commit>`):

```sh
go get github.com/iceroot-network/sdk-go@prod
```

---

## Quickstart

Derive ten offline addresses from an existing recovery phrase using a chain description (`network.json`). Supply `ICEROOT_PHRASE` from a secure input source and `ICEROOT_NETWORK` as the path to `network.json`:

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

---

## API Tour

### Runtime & Concurrency

`New`, `Close`: isolated WebAssembly runtime instance. Calls on one instance are serialized and goroutine-safe; create separate instances for parallel signing. A cancelled or trapped call closes its instance.

### Profiles & Chains

- `NetworkPresets()["devnet"].Profile()`: DNS profile for chain `27668` (`tice` prefix), targeting `https://api-devnet.iceroot.com/api` and indexer `https://api-devnet.iceroot.com/indexer/api`. For the sealed public testnet (`chain_id: 17668`, `tice`, `genesis_hash: 355df584875be7a1f2d5c581afc3e6cb161e70fc9ea114922336139c16a9f454`), `https://api-testnet.iceroot.com/api` and `https://api-testnet.iceroot.com/indexer/api` are live at height 1 ahead of Friday, 11 December 2026 at 18:00 UTC and connectable via custom profile parameters (`NewIDDevnet`); the built-in mainnet preset (`7668`, `ice`) returns `InvalidProfile` until launch.
- `IDDevnet`, `NewIDDevnet`: local or private devnet profile with relays, optional indexer, and pinned chain ID and genesis hash.
- `SDK.LoadIDChain`: strictly parses `network.json` and validates against the profile (`ChainMismatch` or `InvalidNetwork` on error). Release `IDChain` when finished. Use `Capabilities` to check supported network features.

### Recovery Phrases & Accounts

`GeneratePhrase`, `CheckPhrase`, `IDAccountFromPhrase`, `IDAccountFromPhraseBytes`, `IDAccountFromSeed`, `IDAddressPool`:

- New accounts use 24-word recovery phrases; imports accept 18, 21, or 24 words at derivation path `m/44'/1'/account'/0'/index'`. Validator, second, and multisig member keys derive from a 32-byte seed.
- Secret keys stay inside the WebAssembly module: Go receives only the address, public key, and path, and signs via `IDAccount`. Call `Release` when done to wipe key memory. Byte-slice helpers wipe caller buffers after use.

### Keystores

`EncryptKeystore`, `IDAccountFromKeystore`, `ChangeKeystorePassword`, `ReencryptKeystore`, `InspectKeystore`, `ArmorKeystore`, `DearmorKeystore`:

- Shared Argon2id + XChaCha20-Poly1305 encrypted recovery format. Opening a keystore derives `IDAccount` directly inside the module so phrases never cross into Go memory, and password byte slices are wiped after use.
- `IDAccountFromKeystore`, `ChangeKeystorePassword`, and `ReencryptKeystore` enforce a `maxMemoryKib uint32` ceiling (`ParamsOutOfRange` rejected before key derivation; clamped to `[19_456, 524_288]` KiB, so `0` enforces the tightest bound rather than unlimited).

### Messages & Sign-In

`IDAccount.SignMessage`, `IDChain.VerifyMessage`, `IDChain.BuildSignIn`, `IDChain.ParseSignIn`, `IDChain.VerifySignIn`, `IDAccount.SignSignIn`:

- ML-DSA-65 over the off-chain message tag, chain ID, genesis hash, and SHA-256 of UTF-8 text, preventing cross-chain or transaction replay.
- `SignMessage` refuses ownership proofs, account links, and v1/v2 sign-in payloads (`InvalidArgument`).
- `SignSignIn` validates origin, public key, address, network, and timestamps (`InvalidSignIn` with `details.reason`: `format`, `field`, `origin`, `network`, `identity`, `mismatch`, or `expired`). `ParseSignIn` and `VerifySignIn` require non-empty expected `Origin`, `PublicKey`, and `Address`.

### Wallet Transactions

| Method on `IDChain` | Operation |
| --- | --- |
| `DraftTransfer` | Send ROOT to 1 to 256 recipients |
| `DraftAssetTransfer` | Send a native asset to 1 to 256 recipients (fee paid in ROOT) |
| `DraftBurn` | Burn ROOT |
| `DraftVote` | Set validator vote weights in basis points, or withdraw a vote with an empty list |
| `DraftNameRegister` | Register an account name |
| `DraftNameAuthorization` | Grant a claimant permission to claim a name |
| `DraftNameClaim` | Claim a name using the holder's signed authorization |

Amounts are decimal strings in base units. Inspect `IDDraft.Preview` before calling `Sign` (or `Attach` for separately collected witnesses), submit `Bytes` through `Transport`, and release every draft after use. For name claims, sign the authorization with `SignNameAuthorization` and pass the returned fields with holder nonce and next block height to `DraftNameClaim`. Pass relay configuration and network fees in `IDDraftOptions` for live rules (offline drafts default to the first milestone; set `Assets` when drafting offline for chains with active assets).

### Votes, Transport & Finality

- **Votes (`Vote`):** `select`, `evaluate`, `check`, `validate`, `split`, `voter`, `validateSnapshot` using the shared JSON schemas in [`iceroot-sdk-bindings`](https://github.com/iceroot-network/sdk-rust/tree/prod/crates/iceroot-sdk-bindings) (reason strings escape control/direction characters and consecutive ASCII spaces for safe review display).
- **Transport (`SDK.NewTransport`, `Transport.Send`, `DecodeJSON`):** Sends prepared `NodeRequest` calls with the same bounds as the Rust and TypeScript clients. See [docs/transport.md](docs/transport.md) and [docs/memory.md](docs/memory.md).
- **Finality (`IDChain.WaitFinal`, `SDK.FinalityCapabilities`):** Polls `/finality/configuration` and waits for BFT finality on networks that enforce it; returns `FinalityNotEnforced` (never final) on networks that do not. See [waiting for finality](docs/transport.md#waiting-for-finality).

---

## Custodian Example & Testing

`examples/custodian` derives an offline address pool from `network.json`, signs a message in an isolated runtime, and verifies the signature in a second key-free runtime without printing secrets:

```sh
# Set ICEROOT_PHRASE from a secure input source, then:
go run ./examples/custodian -network network.json -count 10
go run ./examples/custodian -network network.json -index 2 -sign "withdrawal approval 7"
```

Run the test suite locally:

```sh
gofmt -l .
go test -count=1 ./...
python3 scripts/notice.py --check
```

---

## IceRoot Ecosystem

| Repository | Description |
| --- | --- |
| [heartwood-core](https://github.com/iceroot-network/heartwood-core) | Rust node implementation for IceRoot |
| [desktop-wallet](https://github.com/iceroot-network/desktop-wallet) | Non-custodial post-quantum desktop wallet with native Rust ML-DSA-65 signing |
| [sdk-rust](https://github.com/iceroot-network/sdk-rust) | Rust SDK core (source of the embedded WebAssembly core) |
| [sdk-typescript](https://github.com/iceroot-network/sdk-typescript) | TypeScript / JavaScript WebAssembly SDK |
| [sdk-go](https://github.com/iceroot-network/sdk-go) | Pure-Go SDK with embedded WebAssembly core (this repository) |
| [programs](https://github.com/iceroot-network/programs) | Public community programs, security bounty record, monthly statements, and payout bindings |

---

## Documentation, Security & License

- **Documentation:** [IceRoot docs](https://docs.iceroot.com) · [Transport & finality](docs/transport.md) · [Memory & secrets](docs/memory.md) · [Development](docs/development.md) · [Measurements](docs/measurements.md) · [Telegram](https://t.me/monolabs_org)
- **Security:** Report vulnerabilities privately via [SECURITY.md](https://github.com/iceroot-network/.github/blob/prod/SECURITY.md). Do not open public issues for vulnerabilities.
- **Contributing:** See [CONTRIBUTING.md](https://github.com/iceroot-network/.github/blob/prod/CONTRIBUTING.md). Outside pull requests are not merged yet. See the Contributing section below.
- **License:** [Apache-2.0](LICENSE). See the License section below.

## Contributing

Outside pull requests are not merged yet. We need a contributor licence agreement first, and it is not live. When it is live, you will sign it once before your first pull request can be merged. Until then, please do not open pull requests with code, text or other files.

Issues are welcome. Please open one for a bug, a question or an idea. Private security reports are welcome too. Send them as the [security policy](https://github.com/iceroot-network/.github/blob/prod/SECURITY.md) describes. Do not put exploit details in a public issue.

## License

The code is licensed under the [Apache License, Version 2.0](LICENSE)
(Apache-2.0). [REUSE.toml](REUSE.toml) lists every path.

The embedded WebAssembly module contains a build of the standalone Heartwood Core cryptographic crates. They are Apache-2.0 too. [NOTICE](NOTICE) lists them and the
third-party credits.

The IceRoot name, the logos and the other brand assets are all rights reserved
and are not covered by this licence. See [TRADEMARK.md](TRADEMARK.md). Copyright
notices are in [COPYRIGHT.md](COPYRIGHT.md).
