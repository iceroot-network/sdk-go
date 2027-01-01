# Send a transfer

This guide sends ROOT from one account to another on the public testnet with the Go SDK. It puts
together the steps that the [README](../README.md) describes one by one: load the chain, derive the
key, connect to a relay, read the next nonce, build the draft with the rules and fees in force,
review it, sign it, submit it and wait for finality.

The program below only prints the draft unless you pass `-send`. Use a test account. Never use the
recovery phrase of a mainnet account here.

## Before you start

- Go 1.26 or later and the SDK: `go get github.com/iceroot-network/sdk-go@prod`.
- The testnet's network description, `network.json`. Heartwood Core ships it in
  [packages/kernel/networks/testnet/network.json](https://github.com/iceroot-network/heartwood-core/blob/prod/packages/kernel/networks/testnet/network.json).
  Save it next to your program.
- The recovery phrase of a testnet account that holds ROOT to send and to pay the fee. An address
  that has never been credited has no account yet, and the relay answers `exists: false` for it.
- The recipient's address. Test network addresses start with `tice1`.

Amounts are decimal strings in base units. ROOT has 18 decimals, so 1 ROOT is
`1000000000000000000`.

## The program

```go
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	iceroot "github.com/iceroot-network/sdk-go"
)

func run() (err error) {
	to := flag.String("to", "", "recipient address (tice1...)")
	amount := flag.String("amount", "", "amount in base units (1 ROOT = 10^18)")
	send := flag.Bool("send", false, "submit the transaction; without it, only print the preview")
	flag.Parse()
	if *to == "" || *amount == "" {
		return fmt.Errorf("give -to and -amount")
	}
	phrase := []byte(os.Getenv("ICEROOT_PHRASE"))
	if len(phrase) == 0 {
		return fmt.Errorf("set ICEROOT_PHRASE to the recovery phrase of the sending account")
	}
	network, err := os.ReadFile(os.Getenv("ICEROOT_NETWORK"))
	if err != nil {
		return err
	}

	ctx := context.Background()
	core, err := iceroot.New(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := core.Close(ctx); err == nil {
			err = closeErr
		}
	}()

	// 1. The public testnet: its relay, its indexer and its pinned identity.
	profile := iceroot.NewIDDevnet(iceroot.IDDevnetOptions{
		Relays:      []string{"https://api-testnet.iceroot.com/api"},
		Indexer:     "https://api-testnet.iceroot.com/indexer/api",
		ChainID:     "17668",
		GenesisHash: "355df584875be7a1f2d5c581afc3e6cb161e70fc9ea114922336139c16a9f454",
	})
	chain, err := core.LoadIDChain(ctx, profile, network)
	if err != nil {
		return err
	}
	defer chain.Release(ctx)

	// 2. The sending key. The phrase bytes are wiped by the call.
	sender, err := core.IDAccountFromPhraseBytes(ctx, chain, phrase, iceroot.AccountOptions{})
	if err != nil {
		return err
	}
	defer sender.Release(ctx)

	// 3. The transport and the relay, held to the chain.
	transport, err := core.NewTransport(ctx, profile, iceroot.TransportOptions{})
	if err != nil {
		return err
	}
	relay, err := chain.ConnectRelay(ctx, transport)
	if err != nil {
		return err
	}
	defer relay.Release(ctx)

	// 4. The next nonce.
	details, _, err := relay.AccountDetails(ctx, transport, sender.Address)
	if err != nil {
		return err
	}
	if !details.Exists {
		return fmt.Errorf("%s has no account on the chain yet: fund it first", sender.Address)
	}
	nonce := details.MempoolNonce + 1

	// 5. The draft, with the rules and fees in force.
	options, err := relay.DraftOptions(ctx, transport, iceroot.IDDraftOptions{})
	if err != nil {
		return err
	}
	draft, err := chain.DraftTransfer(ctx, sender.Address, nonce,
		[]iceroot.IDRecipient{{Address: *to, Amount: *amount}}, options)
	if err != nil {
		return err
	}
	defer draft.Release(ctx)

	preview, _ := json.MarshalIndent(draft.Preview, "", "  ")
	fmt.Printf("transaction %s\n%s\n", draft.ID, preview)
	if !*send {
		fmt.Println("not sent: run again with -send to submit it")
		return nil
	}

	// 6. Sign and submit.
	signed, err := draft.Sign(ctx, iceroot.IDSigner{Account: sender})
	if err != nil {
		return err
	}
	answer, err := relay.Submit(ctx, transport, signed)
	if err != nil {
		return fmt.Errorf("the outcome of %s is unknown; look it up before sending again: %w", signed.ID, err)
	}
	var verdict struct {
		Accepted []struct {
			Hash string `json:"hash"`
		} `json:"accepted"`
		Invalid []struct {
			Error struct {
				Details struct {
					Refusal string `json:"refusal"`
				} `json:"details"`
			} `json:"error"`
		} `json:"invalid"`
	}
	if err = json.Unmarshal(answer, &verdict); err != nil {
		return err
	}
	if len(verdict.Accepted) == 0 {
		if len(verdict.Invalid) == 1 {
			switch refusal := verdict.Invalid[0].Error.Details.Refusal; refusal {
			case "already_in_pool", "already_confirmed":
				fmt.Println("already sent:", refusal)
			default:
				return fmt.Errorf("refused: %s", refusal)
			}
		} else {
			return fmt.Errorf("not accepted: %s", answer)
		}
	}

	// 7. Wait for finality.
	result, err := chain.WaitFinal(ctx, transport, signed.ID, iceroot.FinalityWaitOptions{})
	if err != nil {
		return err
	}
	switch {
	case result.Final:
		fmt.Printf("final in block %d (%s)\n", result.Block.Index, result.Block.Hash)
	case result.Reason == iceroot.FinalityNotEnforced:
		fmt.Println("submitted; this network does not enforce finality")
	default:
		fmt.Println("submitted; the pool let go of it before its block was known:", result.Reason)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

Run it first without `-send` and read the preview. Then run it again with `-send`:

```sh
export ICEROOT_NETWORK=network.json
# Set ICEROOT_PHRASE from a secure input source, then:
go run . -to tice1... -amount 1000000000000000000
go run . -to tice1... -amount 1000000000000000000 -send
```

## What each step does

1. **The profile.** The public testnet is chain `17668` with the prefix `tice` and the genesis hash
   `355df584875be7a1f2d5c581afc3e6cb161e70fc9ea114922336139c16a9f454`. `NewIDDevnet` takes its relay,
   its indexer and both pins. `LoadIDChain` then reads `network.json` strictly and refuses a file of
   another chain (`ChainMismatch`). Release the chain when you are done.
2. **The key.** `IDAccountFromPhraseBytes` derives the key at account 0, index 0
   (`m/44'/1'/0'/0'/0'`) and overwrites the phrase bytes with zeros. The secret key stays inside the
   WebAssembly module; Go gets the address and the public key. `Release` wipes the key. Set
   `AccountOptions.Account` or `Index` to use another address of the same phrase.
3. **The relay.** `NewTransport` sends the requests. It waits 610 milliseconds between two requests,
   which matches a node's allowance of 100 requests per minute. `ConnectRelay` reads the relay's
   `/network/configuration` and refuses a relay of another chain (`WrongChain`). See
   [Transport](transport.md) for the rules of both.
4. **The nonce.** `AccountDetails` reads the account. `Nonce` is the confirmed nonce and
   `MempoolNonce` is the highest nonce of the account's transactions in that node's pool, or `Nonce`
   when there are none. The next transaction's nonce is `MempoolNonce` plus 1. An account's first
   transaction has nonce 1.
5. **The draft.** `DraftOptions` reads the relay's current `/network/configuration` and
   `/network/fees`, so that the draft follows the milestone in force. With no `Fee` in the options,
   the fee is the floor. `DraftTransfer` takes 1 to 256 recipients. `IDDraft.Preview` shows what the
   signature will commit to: the kind, the sender, the nonce, the fee, the fee floor, the memo and
   the outputs. Check it before you sign. To add a memo, set `IDDraftOptions.Memo`: UTF-8 text of at
   most 255 bytes.
6. **Sign and submit.** `Sign` signs with member 0, the key the address came from. `Submit` returns
   the node's answer with four lists: `accepted`, `broadcast`, `excess` and `invalid`. The refusal of
   an invalid transaction is in `error.details.refusal`. `already_in_pool` and `already_confirmed`
   mean the transaction was already taken: do not build a new one at the next nonce. A transaction in
   `excess` found no room in the pool; try again later. HTTP status 422 (nothing accepted) is not an
   error for `Submit`: the answer has the same form.
7. **Finality.** `WaitFinal` asks the relay every two seconds until the transaction is final in a
   block. It ends without that when the network does not enforce finality (`FinalityNotEnforced`)
   or when the pool let go of the transaction before its block was known (`FinalityBlockUnknown`).
   In the second case, find the block in the indexer or the [explorer](https://scan.iceroot.com/?net=testnet)
   and call `WaitFinal` again with `FinalityWaitOptions.Block`. See
   [Waiting for finality](transport.md#waiting-for-finality).

## When Submit returns an error

`Submit` asks the next relay only when the first one certainly did not take the transaction. Any
other failure, such as a connection that dropped after the request was sent or a server error, is
returned at once because nobody knows whether the relay took the transaction. Then:

- do not build a new transaction at the next nonce;
- look the transaction up with `relay.Read(ctx, transport, "mempoolTransaction", ...)` or
  `"blockTransaction"`, or
- send the same signed bytes again (`signed`, not a new draft). A refusal of the repeated send does
  not settle the first one.

The [table in Transport](transport.md#the-relays-reads-and-the-submission) lists every case.

## Accounts with more than one key

The program signs with the key the address came from. That is not enough for an account with a
second key, an account whose key was rotated, or a multisig account. For those, read the raw
`accountDetails` answer (the second value `AccountDetails` returns), pass it to
`IDChain.PlanSigners` with the keys you hold, and use the sender and the signers of the plan. See
"Who signs" in the [README](../README.md#wallet-transactions).
