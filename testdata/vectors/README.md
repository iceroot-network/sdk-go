# Wallet operation vectors

The records are from Rust SDK revision `be1e602`, which mirrors Heartwood Core
`385778a9`, and from the same core revision.

- `I02-transactions.jsonl` contains unedited `tx_encode` records from
  `vectors/heartwood/id/I02.jsonl` in the Rust SDK.
- `I03-name-authorization.jsonl` contains all four `name_transfer_signing_message` records
  from `vectors/heartwood/id/I03.jsonl` in the Rust SDK.
- `asset-transfer.json` is record `ac-rules:100` from
  `vectors/ac-signed/ac-rules.jsonl` in the core. `ac-keys.json` is the key catalog from the
  same directory.
