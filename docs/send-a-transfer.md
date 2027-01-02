# Send a transfer

This guide sends ROOT from one account to another on the public testnet with the Go SDK. It puts
together the steps that the [README](../README.md) describes one by one: load the chain, derive the
key, connect to a relay, read the next nonce, build the draft with the rules and fees in force,
review it, sign it, submit it and wait for finality.

The program below builds the draft once, prints its preview and asks you to confirm that same
draft. It signs and submits only when you answer `y`. Use a test account. Never use the recovery
phrase of a mainnet account here.

## Before you start

- Go 1.26 or later and the SDK: `go get github.com/iceroot-network/sdk-go@prod`. This guide was
  checked against `prod` at commit `4e67344`; pin it with `@4e67344` to get what the guide
  describes. The program also reads the phrase without echo with `golang.org/x/term`:
  `go get golang.org/x/term`.
- The testnet's network description, `network.json`. Heartwood Core ships it in
  [packages/kernel/networks/testnet/network.json](https://github.com/iceroot-network/heartwood-core/blob/prod/packages/kernel/networks/testnet/network.json).
  Save it next to your program, or give its path with `-network`.
- The recovery phrase of a testnet account that holds ROOT to send and to pay the fee. The program
  asks for it in the terminal. An address that has never been credited has no account yet, and the
  relay answers `exists: false` for it.
- The recipient's address. Test network addresses start with `tice1`.

Amounts are decimal strings in base units. ROOT has 18 decimals, so 1 ROOT is
`1000000000000000000`.

## The program

```go
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	iceroot "github.com/iceroot-network/sdk-go"
	"golang.org/x/term"
)

func run() (err error) {
	to := flag.String("to", "", "recipient address (tice1...)")
	amount := flag.String("amount", "", "amount in base units (1 ROOT = 10^18)")
	networkFile := flag.String("network", "network.json", "the testnet's network description")
	flag.Parse()
	if *to == "" || *amount == "" {
		return errors.New("give -to and -amount")
	}
	network, err := os.ReadFile(*networkFile)
	if err != nil {
		return err
	}

	// Ctrl-C ends the context, so that every deferred release below still runs.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	core, err := iceroot.New(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := core.Close(context.Background()); err == nil {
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
	defer chain.Release(context.Background())

	// 2. The sending key. The phrase is read without echo into bytes, which the call wipes;
	// the deferred clear wipes them on every other way out.
	phrase, err := readLine(ctx, "Recovery phrase of the sending account (not shown): ", true)
	defer clear(phrase)
	if err != nil {
		return err
	}
	sender, err := core.IDAccountFromPhraseBytes(ctx, chain, phrase, iceroot.AccountOptions{})
	if err != nil {
		return err
	}
	defer sender.Release(context.Background())

	// 3. The transport and the relay, held to the chain.
	transport, err := core.NewTransport(ctx, profile, iceroot.TransportOptions{})
	if err != nil {
		return err
	}
	relay, err := chain.ConnectRelay(ctx, transport)
	if err != nil {
		return err
	}
	defer relay.Release(context.Background())

	// 4. The next nonce.
	details, _, err := relay.AccountDetails(ctx, transport, sender.Address)
	if err != nil {
		return err
	}
	if !details.Exists {
		return fmt.Errorf("%s has no account on the chain yet: fund it first", sender.Address)
	}
	nonce := details.MempoolNonce + 1

	// 5. The draft, with the rules and fees in force, built once. The reader confirms this
	// draft, and this draft is the one that is signed.
	options, err := relay.DraftOptions(ctx, transport, iceroot.IDDraftOptions{})
	if err != nil {
		return err
	}
	draft, err := chain.DraftTransfer(ctx, sender.Address, nonce,
		[]iceroot.IDRecipient{{Address: *to, Amount: *amount}}, options)
	if err != nil {
		return err
	}
	defer draft.Release(context.Background())

	preview, err := json.MarshalIndent(draft.Preview, "", "  ")
	if err != nil {
		return fmt.Errorf("cannot show the preview, so nothing is signed: %w", err)
	}
	fmt.Printf("transaction %s\n%s\n", draft.ID, preview)
	answer, err := readLine(ctx, "Sign and submit this transaction? [y/N] ", false)
	if err != nil {
		return err
	}
	if reply := strings.ToLower(strings.TrimSpace(string(answer))); reply != "y" && reply != "yes" {
		fmt.Println("not sent")
		return nil
	}

	// 6. Sign and submit.
	signed, err := draft.Sign(ctx, iceroot.IDSigner{Account: sender})
	if err != nil {
		return err
	}
	if signed.ID != draft.ID {
		return fmt.Errorf("signed %s, not the confirmed %s: not sent", signed.ID, draft.ID)
	}
	reply, err := relay.Submit(ctx, transport, signed)
	if err != nil {
		return fmt.Errorf("the outcome of %s is unknown; look it up before sending again: %w", signed.ID, err)
	}
	if err = readVerdict(reply, signed.ID); err != nil {
		return err
	}

	// 7. Wait for finality.
	result, err := chain.WaitFinal(ctx, transport, signed.ID, iceroot.FinalityWaitOptions{})
	if err != nil {
		return fmt.Errorf("%s was taken, but the wait for finality failed; look it up: %w", signed.ID, err)
	}
	switch {
	case result.Final:
		fmt.Printf("%s is final in block %d (%s)\n", signed.ID, result.Block.Index, result.Block.Hash)
	case result.Reason == iceroot.FinalityNotEnforced:
		fmt.Printf("%s submitted; this network does not enforce finality\n", signed.ID)
	default:
		fmt.Printf("%s submitted; the pool let go of it before its block was known (%s): look it up\n",
			signed.ID, result.Reason)
	}
	return nil
}

// readVerdict reads the node's answer to the submission of the transaction id. It returns nil when
// the node took the transaction, now or earlier, and an error that names id otherwise.
func readVerdict(reply json.RawMessage, id string) error {
	type identifier struct {
		Hash string `json:"hash"`
	}
	var verdict struct {
		Accepted []identifier `json:"accepted"`
		Excess   []struct {
			Transaction identifier `json:"transaction_identifier"`
			Reason      string     `json:"reason"`
		} `json:"excess"`
		Invalid []struct {
			Transaction *identifier `json:"transaction_identifier"`
			Error       struct {
				Details struct {
					Refusal string `json:"refusal"`
				} `json:"details"`
			} `json:"error"`
		} `json:"invalid"`
	}
	if err := json.Unmarshal(reply, &verdict); err != nil {
		return fmt.Errorf("unclear answer for %s; look it up before sending again: %w", id, err)
	}
	switch {
	case len(verdict.Accepted) == 1 && len(verdict.Excess) == 0 && len(verdict.Invalid) == 0 &&
		verdict.Accepted[0].Hash == id:
		fmt.Println("accepted:", id)
		return nil
	case len(verdict.Excess) == 1 && len(verdict.Accepted) == 0 && len(verdict.Invalid) == 0 &&
		verdict.Excess[0].Transaction.Hash == id:
		return fmt.Errorf("%s found no room in the pool (%s) and was not taken: try again later",
			id, verdict.Excess[0].Reason)
	case len(verdict.Invalid) == 1 && len(verdict.Accepted) == 0 && len(verdict.Excess) == 0 &&
		(verdict.Invalid[0].Transaction == nil || verdict.Invalid[0].Transaction.Hash == id):
		switch refusal := verdict.Invalid[0].Error.Details.Refusal; refusal {
		case "already_in_pool", "already_confirmed":
			fmt.Printf("already taken: %s (%s)\n", id, refusal)
			return nil
		default:
			return fmt.Errorf("%s refused: %s", id, refusal)
		}
	}
	return fmt.Errorf("unclear answer for %s; look it up before sending again: %s", id, reply)
}

// readLine reads one line from the terminal; with hide set, what is typed is not shown. Ctrl-C
// puts the terminal back and returns the context's error.
func readLine(ctx context.Context, prompt string, hide bool) ([]byte, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return nil, errors.New("run this program in a terminal")
	}
	state, err := term.GetState(fd)
	if err != nil {
		return nil, err
	}
	fmt.Fprint(os.Stderr, prompt)
	type input struct {
		line []byte
		err  error
	}
	done := make(chan input, 1)
	go func() {
		var in input
		if hide {
			in.line, in.err = term.ReadPassword(fd)
		} else {
			var b [1]byte
			for {
				if _, in.err = os.Stdin.Read(b[:]); in.err != nil || b[0] == '\n' {
					break
				}
				in.line = append(in.line, b[0])
			}
		}
		done <- in
	}()
	select {
	case in := <-done:
		if hide {
			fmt.Fprintln(os.Stderr)
		}
		return in.line, in.err
	case <-ctx.Done():
		_ = term.Restore(fd, state)
		fmt.Fprintln(os.Stderr)
		return nil, ctx.Err()
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

Run it in a terminal, type the recovery phrase when asked (it is not shown), read the preview and
answer `y` to sign and submit that transaction. Any other answer sends nothing:

```sh
go run . -to tice1... -amount 1000000000000000000
```

## What each step does

1. **The profile.** The public testnet is chain `17668` with the prefix `tice` and the genesis hash
   `355df584875be7a1f2d5c581afc3e6cb161e70fc9ea114922336139c16a9f454`. `NewIDDevnet` takes its relay,
   its indexer and both pins. `LoadIDChain` then reads `network.json` strictly and refuses a file of
   another chain (`ChainMismatch`). Release the chain when you are done.
2. **The key.** The phrase is read from the terminal without echo, as bytes. It is never an
   environment variable, a flag or a Go string: [Memory & secret handling](memory.md) explains that
   Go strings cannot be wiped. `IDAccountFromPhraseBytes` derives the key at account 0, index 0
   (`m/44'/1'/0'/0'/0'`) and overwrites the phrase bytes with zeros; the deferred `clear` wipes them
   on every other way out, and Ctrl-C ends the context so that the deferred calls still run. The
   secret key stays inside the WebAssembly module; Go gets the address and the public key. `Release`
   wipes the key. Set `AccountOptions.Account` or `Index` to use another address of the same phrase.
3. **The relay.** `NewTransport` sends the requests. By default it waits 610 milliseconds between
   two requests, at most about 98 requests per minute; `TransportOptions.MinInterval` changes it. A
   node's API allows each client address 300 requests per 60 seconds by default
   (`plugins.rateLimit`), and an operator can set another limit. `ConnectRelay` reads the relay's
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
   the outputs. The program builds the draft once, stops without signing if the preview cannot be
   shown, and signs only the draft you confirmed: running it again builds a new draft, whose nonce
   or fee may differ. To add a memo, set `IDDraftOptions.Memo`: UTF-8 text of at most 255 bytes.
6. **Sign and submit.** `Sign` signs with member 0, the key the address came from. The program checks
   that the signed transaction has the ID you confirmed. `Submit` returns the node's answer with four
   lists: `accepted`, `broadcast`, `excess` and `invalid`. The program takes the transaction as sent
   only when `accepted` names its ID. A transaction in `excess` found no room in the pool
   (`pool_full` or `sender_pool_limit`) and was not taken; try again later. The refusal of an
   invalid transaction is in `error.details.refusal`. `already_in_pool` and `already_confirmed` mean
   the transaction was already taken: do not build a new one at the next nonce. Any other answer is
   unclear, and the program prints the ID to look it up. HTTP status 422 (nothing accepted) is not an
   error for `Submit`: the answer has the same form.
7. **Finality.** `WaitFinal` asks the relay every two seconds until the transaction is final in a
   block. It ends without that when the network does not enforce finality (`FinalityNotEnforced`)
   or when the pool let go of the transaction before its block was known (`FinalityBlockUnknown`).
   In the second case, find the block in the indexer or the [explorer](https://scan.iceroot.com/?net=testnet)
   and call `WaitFinal` again with `FinalityWaitOptions.Block`. If the wait fails, the program prints
   the transaction's ID so that you can look it up. See
   [Waiting for finality](transport.md#waiting-for-finality).

## When Submit returns an error

`Submit` asks the next relay only when the first one certainly did not take the transaction. Any
other failure, such as a connection that dropped after the request was sent or a server error, is
returned at once because nobody knows whether the relay took the transaction. The program then
prints the transaction's ID and stops. Then:

- do not build a new transaction at the next nonce;
- look the transaction up by its ID with `relay.Read(ctx, transport, "mempoolTransaction", ...)` or
  `"blockTransaction"`, or in the [explorer](https://scan.iceroot.com/?net=testnet), or
- in a program that keeps it, send the same signed bytes again (`signed`, not a new draft). A
  refusal of the repeated send does not settle the first one.

The [table in Transport](transport.md#the-relays-reads-and-the-submission) lists every case.

## Accounts with more than one key

The program signs with the key the address came from. That is not enough for an account with a
second key, an account whose key was rotated, or a multisig account. For those, read the raw
`accountDetails` answer (the second value `AccountDetails` returns), pass it to
`IDChain.PlanSigners` with the keys you hold, and use the sender and the signers of the plan. See
"Who signs" in the [README](../README.md#wallet-transactions).
