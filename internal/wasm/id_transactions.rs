//! Transaction, offer and authorization drafts, relay reads and transaction decoding for the Go
//! host. Encoding and signing use the shared SDK bindings. Drafts, offers and the keys that sign
//! them stay in the same session.
//!
//! Operations (every name begins with `id`; keys, chains, drafts, offers, relays and calls are
//! held by handle):
//!
//! | Operation | Arguments | Result |
//! |---|---|---|
//! | `idDraft<Kind>` | `chain`, `sender`, `nonce`, `options`, `configuration?`, `networkFees?`, `offline?` and the arguments of the kind | `{ handle, id, preview, unsignedBytes, signingPayload, createdAsset?, escrowIds? }` |
//! | `idDraftSign`, `idDraftAttach`, `idDraftWitness`, `idDraftRelease` | `draft` and `signers`, `witnesses` or `member` and `key` | the signed transaction, the witness entry or nothing |
//! | `idOfferNew`, `idOfferSign`, `idOfferWitness`, `idOfferAttach`, `idOfferRelease` | a swap offer's terms and its signers | the offer, its signed form |
//! | `idOfferRead`, `idOfferVerify`, `idSignedOfferRelease` | an offer file or the bytes of a swap's offer | the signed offer |
//! | `idAccountSigner` | `chain`, `details`, `keys` | the sender and the members that sign for an account |
//! | `idCheckTimeLockMinimum`, `idCheckHtlcExpiry`, `idCheckOfferExpiry` | the rule's inputs | nothing, or `BuildRefused` |
//! | `idHtlcSecretNew`, `idHtlcHashLock` | `secret` | a secret or a hash lock |
//! | `idTransactionDecode`, `idTransactionVerify` | `chain`, `bytes`, `configuration?`, `signers` | the readable transaction, or nothing |
//! | `idRelayNew`, `idRelayAccept`, `idRelayPrepare`, `idRelayRelease`, `idCallDecode`, `idCallRelease` | a relay's answers and the read to prepare | the request to send and the decoded answer |
//!
//! `<Kind>` is one of `Transfer`, `AssetTransfer`, `Burn`, `BurnAsset`, `Vote`, `NameRegister`,
//! `NameClaim`, `SecondKeyRegister`, `KeyRotate`, `MultisigRegister`, `ShareDeclare`,
//! `ValidatorRegister`, `ValidatorUpdate`, `ValidatorResign`, `AssetCreate`,
//! `AssetMetadataUpdate`, `AuthorityPropose`, `AuthorityAccept`, `AuthorityCancel`,
//! `AuthorityRenounce`, `AssetExit`, `TimeLockTransfer`, `TimeLockClaim`, `HtlcLock`, `HtlcClaim`,
//! `HtlcRefund` and `Swap`.
//!
//! Without `configuration` the builder uses the first milestone's fees and rules; `options.assets`
//! and `offline` (`{ assetFees, assets, timeLocks, htlc, swaps, timeLockMaxEntries,
//! timeLockMinWholeUnits, htlcMinLockBlocks }`) select the asset release's rules for an offline
//! build. With `configuration` (the relay's `/network/configuration` body) the milestone in force
//! decides.

use iceroot_sdk_bindings::id::api::{
    PreparedCall, Session as RelaySession, signing_facts as bindings_signing_facts,
};
use iceroot_sdk_bindings::id::build::{Authorization, Builder, Draft, Signed};
use iceroot_sdk_bindings::id::chain::{FeeScheduleHandle, IdChainHandle};
use iceroot_sdk_bindings::id::keys::IdKey;
use iceroot_sdk_bindings::id::offer::{Offer, SignedOffer, hash_lock, new_secret};
use iceroot_sdk_bindings::id::{hex_encode, signer};
use iceroot_sdk_bindings::{BindingError, Result};
use iceroot_sdk_id::relay::MilestoneFacts;
use iceroot_sdk_id::IdTransaction;
use iceroot_sdk_id::wire::{Operation, SeedbedFeatures, TimeLockBounds, TxRules};
use serde_json::{Value, json};

use crate::dispatch::{bytes, field, number, optional_number, parsed, profile, raw, text};

use super::IdState;

/// The most relays, calls, offers and drafts one session holds: a host that forgets to release
/// them gets an error, not an unbounded session.
const MAX_HELD: usize = 4096;

fn held_full(what: &str) -> BindingError {
    BindingError::argument(format!("too many {what} are held; release some"))
}

/// A handle argument that is `null` or left out is no handle.
fn handle_of(v: &Value, name: &str) -> Result<Option<u32>> {
    optional_number(v, name)
}

impl IdState {
    pub(super) fn transaction_call(&mut self, op: &str, v: &Value) -> Result<Value> {
        match op {
            "idAddressText" => Ok(json!(self.chain(v)?.address_text(text(v, "address")?)?)),
            op if op.starts_with("idDraft")
                && !matches!(
                    op,
                    "idDraftSign"
                        | "idDraftAttach"
                        | "idDraftWitness"
                        | "idDraftRelease"
                        | "idDraftNameAuthorization"
                ) =>
            {
                self.build_transaction(op, v)
            }
            "idDraftSign" | "idDraftAttach" => {
                let draft = self.held_draft(v)?;
                let signed = if op == "idDraftSign" {
                    draft.sign(&self.signing_keys(v)?)?
                } else {
                    draft.attach(&raw(v, "witnesses")?)?
                };
                Ok(signed_transaction(&signed))
            }
            "idDraftWitness" => {
                let draft = self.held_draft(v)?;
                let member = u8::try_from(number(v, "member")?)
                    .map_err(|_| BindingError::argument("member is out of range"))?;
                parsed(draft.witness(member, self.key(v)?)?)
            }
            "idDraftRelease" => {
                self.drafts.remove(&number(v, "draft")?);
                Ok(Value::Null)
            }
            "idDraftNameAuthorization" => {
                let chain_handle = number(v, "chain")?;
                let chain = self.chain(v)?;
                let request = field(v, "request")?;
                let authorization = Authorization::new(
                    chain,
                    text(request, "name")?,
                    text(request, "holder")?,
                    text(request, "claimant")?,
                    text(request, "holderNonce")?,
                    number(request, "expiry")?,
                )?;
                let preview = parsed(authorization.preview(chain))?;
                let id = self.handle()?;
                let response = json!({
                    "handle": id,
                    "preview": preview,
                    "signingPayload": hex_encode(&authorization.message()),
                });
                self.authorizations
                    .insert(id, (chain_handle, authorization));
                Ok(response)
            }
            "idNameAuthorizationSign" => {
                let (chain_handle, authorization) = self
                    .authorizations
                    .get(&number(v, "draft")?)
                    .ok_or_else(|| {
                    BindingError::argument("authorization draft is released or unknown")
                })?;
                let chain = self
                    .chains
                    .get(chain_handle)
                    .ok_or_else(|| BindingError::argument("chain is released or unknown"))?;
                parsed(authorization.sign(&self.signing_keys(v)?)?.to_json(chain))
            }
            "idNameAuthorizationRelease" => {
                self.authorizations.remove(&number(v, "draft")?);
                Ok(Value::Null)
            }
            "idAccountSigner" => self.account_signer(v),
            "idKeyProve" => {
                let builder = transaction_builder(self.chain(v)?, v)?;
                parsed(builder.prove(text(v, "role")?, self.key(v)?)?)
            }
            "idCheckTimeLockMinimum" => {
                let builder = check_builder(self.chain(v)?, v)?;
                let decimals = u8::try_from(number(v, "decimals")?)
                    .map_err(|_| BindingError::argument("decimals is out of range"))?;
                builder.check_time_lock_minimum(decimals, &raw(v, "entries")?)?;
                Ok(Value::Null)
            }
            "idCheckHtlcExpiry" => {
                let builder = check_builder(self.chain(v)?, v)?;
                builder.check_htlc_expiry(text(v, "nextHeight")?, number(v, "expiryHeight")?)?;
                Ok(Value::Null)
            }
            "idCheckOfferExpiry" => {
                Builder::check_offer_expiry(text(v, "nextHeight")?, number(v, "expiryHeight")?)?;
                Ok(Value::Null)
            }
            "idHtlcSecretNew" => Ok(json!(new_secret()?)),
            "idHtlcHashLock" => Ok(json!(hash_lock(text(v, "secret")?)?)),
            "idTransactionDecode" => {
                let chain = self.chain(v)?;
                let signed = decode_transaction(chain, v)?;
                parsed(signed.summary(chain.hrp().as_str())?)
            }
            "idTransactionVerify" => {
                let chain = self.chain(v)?;
                let signed = decode_transaction(chain, v)?;
                signed.verify_signers(chain, &self.signing_keys(v)?)?;
                Ok(Value::Null)
            }
            "idTransactionOffer" => {
                // The maker's offer a swap carries, as a signed offer: its terms and witness.
                let chain = self.chain(v)?;
                let facts = read_facts(chain, v)?;
                let rules = TxRules {
                    seedbed: facts.seedbed,
                    time_locks: facts.time_locks,
                    ..TxRules::default()
                };
                let read = IdTransaction::decode(&bytes(v, "bytes")?, &rules)
                    .map_err(BindingError::from)?;
                let Operation::Swap(swap) = &read.inner().unsigned().operation else {
                    return Err(BindingError::argument("the transaction is not a swap"));
                };
                let offer = SignedOffer::from_bytes(chain, &swap.to_bytes())?;
                self.hold_signed_offer(offer)
            }
            "idSigningFacts" => {
                let schedule = FeeScheduleHandle::from_next_block_fees(&raw(v, "networkFees")?)?;
                let length = number(v, "length")?;
                let signatures = number(v, "signatures")?;
                parsed(bindings_signing_facts(
                    &raw(v, "details")?,
                    &raw(v, "pending")?,
                    &schedule,
                    text(v, "kind")?,
                    length,
                    signatures,
                )?)
            }
            op if op.starts_with("idOffer") || op == "idSignedOfferRelease" => {
                self.offer_call(op, v)
            }
            op if op.starts_with("idRelay") || op.starts_with("idCall") => self.relay_call(op, v),
            _ => Err(BindingError::argument("unknown operation")),
        }
    }

    fn held_draft(&self, v: &Value) -> Result<&Draft> {
        self.drafts
            .get(&number(v, "draft")?)
            .ok_or_else(|| BindingError::argument("draft is released or unknown"))
    }

    /// The key named `name` of the request, which must be held in this session.
    fn key_named(&self, v: &Value, name: &str) -> Result<&IdKey> {
        self.keys.get(&number(v, name)?).ok_or_else(|| {
            BindingError::new(
                "KeyReleased",
                "key is released or belongs to another session",
            )
        })
    }

    /// A key a key operation introduces, with its proof of possession for the slot `role`: the
    /// request's `name` is `{ publicKey, proof }` made elsewhere, or the handle of a held key
    /// whose proof is made here, bound to the builder's sender, nonce and chain.
    fn proven(&self, builder: &Builder, v: &Value, name: &str, role: &str) -> Result<String> {
        let given = field(v, name)?;
        if given.is_object() {
            return Ok(given.to_string());
        }
        builder.prove(role, self.key_named(v, name)?)
    }

    fn build_transaction(&mut self, op: &str, v: &Value) -> Result<Value> {
        if self.drafts.len() >= MAX_HELD {
            return Err(held_full("drafts"));
        }
        let chain = self.chain(v)?;
        let builder = transaction_builder(chain, v)?;
        let asset = || text(v, "asset");
        let draft = match op {
            "idDraftTransfer" => builder.transfer(&raw(v, "outputs")?)?,
            "idDraftAssetTransfer" => builder.transfer_asset(asset()?, &raw(v, "outputs")?)?,
            "idDraftBurn" => builder.burn(text(v, "amount")?)?,
            "idDraftBurnAsset" => builder.burn_asset(asset()?, text(v, "amount")?)?,
            "idDraftVote" => builder.vote(&raw(v, "entries")?)?,
            "idDraftNameRegister" => builder.name_register(text(v, "name")?)?,
            "idDraftNameClaim" => builder.name_claim(
                &Authorization::from_json(chain, &raw(v, "authorization")?)?,
                text(v, "holderNonceNow")?,
                text(v, "nextHeight")?,
            )?,
            "idDraftSecondKeyRegister" => {
                let proven = self.proven(&builder, v, "secondKey", "second")?;
                builder.second_key_register(&proven)?
            }
            "idDraftKeyRotate" => {
                let target = text(v, "target")?;
                // The role of the proof is the target's: an unknown target is refused here.
                if !matches!(target, "account" | "second") {
                    return Err(BindingError::argument(
                        "a rotation target is \"account\" or \"second\"",
                    ));
                }
                let proven = self.proven(&builder, v, "newKey", target)?;
                builder.key_rotate(target, &proven)?
            }
            "idDraftMultisigRegister" => {
                let threshold = u8::try_from(number(v, "threshold")?)
                    .map_err(|_| BindingError::argument("threshold is out of range"))?;
                builder.multisig_register(threshold, &raw(v, "members")?)?
            }
            "idDraftShareDeclare" => {
                let share = u16::try_from(number(v, "shareBasisPoints")?)
                    .map_err(|_| BindingError::argument("shareBasisPoints is out of range"))?;
                let days = u8::try_from(number(v, "intervalDays")?)
                    .map_err(|_| BindingError::argument("intervalDays is out of range"))?;
                builder.share_declare(share, days, text(v, "payout")?)?
            }
            "idDraftValidatorRegister" => {
                let consensus = self.proven(&builder, v, "consensusKey", "consensus")?;
                let node = self.proven(&builder, v, "nodeKey", "node")?;
                let name = match v.get("name") {
                    None | Some(Value::Null) => None,
                    Some(_) => Some(text(v, "name")?),
                };
                builder.validator_register(name, &consensus, &node)?
            }
            "idDraftValidatorUpdate" => {
                let slot = text(v, "slot")?;
                if !matches!(slot, "consensus" | "node") {
                    return Err(BindingError::argument(
                        "a validator key slot is \"consensus\" or \"node\"",
                    ));
                }
                let proven = self.proven(&builder, v, "newKey", slot)?;
                builder.validator_update(slot, &proven)?
            }
            "idDraftValidatorResign" => builder.validator_resign(text(v, "kind")?)?,
            "idDraftAssetCreate" => builder.asset_create(&raw(v, "spec")?)?,
            "idDraftAssetMetadataUpdate" => {
                builder.asset_metadata_update(asset()?, &raw(v, "metadata")?)?
            }
            "idDraftAuthorityPropose" => builder.authority_propose(asset()?, text(v, "holder")?)?,
            "idDraftAuthorityAccept" => builder.authority_accept(asset()?)?,
            "idDraftAuthorityCancel" => builder.authority_cancel(asset()?)?,
            "idDraftAuthorityRenounce" => builder.authority_renounce(asset()?)?,
            "idDraftAssetExit" => builder.asset_exit(asset()?, text(v, "amount")?)?,
            "idDraftTimeLockTransfer" => {
                builder.time_lock_transfer(asset()?, &raw(v, "entries")?)?
            }
            "idDraftTimeLockClaim" => builder.time_lock_claim(asset()?, &raw(v, "ids")?)?,
            "idDraftHtlcLock" => builder.htlc_lock(
                asset()?,
                text(v, "recipient")?,
                text(v, "amount")?,
                text(v, "hashLock")?,
                number(v, "expiryHeight")?,
            )?,
            "idDraftHtlcClaim" => {
                builder.htlc_claim(asset()?, text(v, "lockId")?, text(v, "secret")?)?
            }
            "idDraftHtlcRefund" => builder.htlc_refund(asset()?, text(v, "lockId")?)?,
            "idDraftSwap" => {
                let offer = self
                    .signed_offers
                    .get(&number(v, "offer")?)
                    .ok_or_else(|| BindingError::argument("offer is released or unknown"))?;
                builder.swap(offer)?
            }
            _ => return Err(BindingError::argument("unknown operation")),
        };
        // The first transaction of an account carries its key, so it reads back only with the key
        // (`key`, when the host names it).
        let first_key = match handle_of(v, "key")? {
            Some(_) => Some(self.key(v)?),
            None => None,
        };
        let preview = parsed(draft.preview_for(chain.hrp().as_str(), first_key)?)?;
        let mut response = json!({
            "handle": 0,
            "id": draft.id(),
            "preview": preview,
            "unsignedBytes": hex_encode(&draft.unsigned_bytes()?),
            "signingPayload": hex_encode(&draft.signing_payload()),
        });
        if let Some(created) = draft.created_asset() {
            response["createdAsset"] = json!(created);
        }
        let escrows = parsed(draft.escrow_ids())?;
        if escrows.as_array().is_some_and(|ids| !ids.is_empty()) {
            response["escrowIds"] = escrows;
        }
        let id = self.handle()?;
        response["handle"] = json!(id);
        self.drafts.insert(id, draft);
        Ok(response)
    }

    fn signing_keys(&self, v: &Value) -> Result<Vec<(u8, &IdKey)>> {
        let signers = field(v, "signers")?
            .as_array()
            .ok_or_else(|| BindingError::argument("signers must be an array"))?;
        if signers.is_empty() {
            return Err(BindingError::argument(
                "a signature needs at least one signer",
            ));
        }
        signers
            .iter()
            .map(|signer| {
                let member = u8::try_from(number(signer, "member")?)
                    .map_err(|_| BindingError::argument("member is out of range"))?;
                Ok((member, self.key(signer)?))
            })
            .collect()
    }

    /// Which of the held keys sign for an account, from its `accountDetails` record.
    fn account_signer(&self, v: &Value) -> Result<Value> {
        let chain = self.chain(v)?;
        let handles = field(v, "keys")?
            .as_array()
            .ok_or_else(|| BindingError::argument("keys is an array of key handles"))?;
        let mut candidates: Vec<(u32, &IdKey)> = Vec::new();
        for handle in handles {
            let handle = handle
                .as_u64()
                .and_then(|handle| u32::try_from(handle).ok())
                .ok_or_else(|| BindingError::argument("a key handle is a number"))?;
            // A handle named twice is one key.
            if candidates.iter().any(|(held, _)| *held == handle) {
                continue;
            }
            let key = self.keys.get(&handle).ok_or_else(|| {
                BindingError::new(
                    "KeyReleased",
                    "key is released or belongs to another session",
                )
            })?;
            candidates.push((handle, key));
        }
        let plan = signer::plan(&raw(v, "details")?, chain.hrp(), &candidates)?;
        Ok(json!({
            "address": plan.address,
            "state": plan.state,
            "members": plan
                .members
                .iter()
                .map(|(member, key)| json!({ "member": member, "key": key }))
                .collect::<Vec<_>>(),
        }))
    }

    fn offer_call(&mut self, op: &str, v: &Value) -> Result<Value> {
        match op {
            "idOfferNew" => {
                if self.offers.len() >= MAX_HELD {
                    return Err(held_full("offers"));
                }
                let offer = Offer::new(self.chain(v)?, &raw(v, "terms")?)?;
                let response = json!({
                    "preview": parsed(offer.preview())?,
                    "id": offer.id(),
                    "signingPayload": hex_encode(&offer.signing_payload()?),
                });
                let handle = self.handle()?;
                self.offers.insert(handle, offer);
                Ok(merge(response, json!({ "handle": handle })))
            }
            "idOfferSign" | "idOfferAttach" => {
                let offer = self.held_offer(v)?;
                let signed = if op == "idOfferSign" {
                    let carry = v.get("carryKey").and_then(Value::as_bool).unwrap_or(false);
                    offer.sign(&self.signing_keys(v)?, carry)?
                } else {
                    offer.with_witness(&raw(v, "witnesses")?)?
                };
                self.hold_signed_offer(signed)
            }
            "idOfferWitness" => {
                let offer = self.held_offer(v)?;
                let member = u8::try_from(number(v, "member")?)
                    .map_err(|_| BindingError::argument("member is out of range"))?;
                let carry = v.get("carryKey").and_then(Value::as_bool).unwrap_or(false);
                parsed(offer.witness(member, self.key(v)?, carry)?)
            }
            "idOfferRelease" => {
                self.offers.remove(&number(v, "offer")?);
                Ok(Value::Null)
            }
            "idOfferRead" => {
                let chain = self.chain(v)?;
                let signed = match v.get("file") {
                    Some(_) => SignedOffer::from_file(chain, text(v, "file")?)?,
                    None => SignedOffer::from_bytes(chain, &bytes(v, "bytes")?)?,
                };
                self.hold_signed_offer(signed)
            }
            "idOfferVerify" => {
                let offer = self
                    .signed_offers
                    .get(&number(v, "signedOffer")?)
                    .ok_or_else(|| BindingError::argument("offer is released or unknown"))?;
                let account = match handle_of(v, "key")? {
                    Some(_) => Some(self.key(v)?),
                    None => None,
                };
                let second = match handle_of(v, "secondKey")? {
                    Some(_) => Some(self.key_named(v, "secondKey")?),
                    None => None,
                };
                offer.verify(account, second)?;
                Ok(Value::Null)
            }
            "idSignedOfferRelease" => {
                self.signed_offers.remove(&number(v, "signedOffer")?);
                Ok(Value::Null)
            }
            _ => Err(BindingError::argument("unknown operation")),
        }
    }

    fn held_offer(&self, v: &Value) -> Result<&Offer> {
        self.offers
            .get(&number(v, "offer")?)
            .ok_or_else(|| BindingError::argument("offer is released or unknown"))
    }

    fn hold_signed_offer(&mut self, signed: SignedOffer) -> Result<Value> {
        if self.signed_offers.len() >= MAX_HELD {
            return Err(held_full("signed offers"));
        }
        let response = json!({
            "summary": parsed(signed.summary())?,
            "file": signed.to_file(),
            "bytes": hex_encode(&signed.to_bytes()),
        });
        let handle = self.handle()?;
        self.signed_offers.insert(handle, signed);
        Ok(merge(response, json!({ "handle": handle })))
    }

    fn relay_call(&mut self, op: &str, v: &Value) -> Result<Value> {
        match op {
            "idRelayNew" => {
                if self.relays.len() >= MAX_HELD {
                    return Err(held_full("relays"));
                }
                let session = RelaySession::new(&profile(v)?, text(v, "network")?)?;
                let call = session.configuration();
                let request = parsed(call.request())?;
                let handle = self.handle()?;
                self.relays.insert(handle, session);
                Ok(json!({ "handle": handle, "request": request }))
            }
            "idRelayAccept" => {
                let session = self
                    .relays
                    .get_mut(&number(v, "relay")?)
                    .ok_or_else(|| BindingError::argument("relay is released or unknown"))?;
                let body = text(v, "body")?.as_bytes().to_vec();
                let status = u16::try_from(number(v, "status")?)
                    .map_err(|_| BindingError::argument("status must be an HTTP status"))?;
                let headers = v.get("headers").map_or_else(String::new, Value::to_string);
                parsed(session.accept_configuration(status, &headers, &body)?)
            }
            "idRelayPrepare" => {
                if self.calls.len() >= MAX_HELD {
                    return Err(held_full("calls"));
                }
                let session = self
                    .relays
                    .get(&number(v, "relay")?)
                    .ok_or_else(|| BindingError::argument("relay is released or unknown"))?;
                let call: PreparedCall = session.prepare(text(v, "operation")?, &raw(v, "args")?)?;
                let request = parsed(call.request())?;
                let handle = self.handle()?;
                self.calls.insert(handle, call);
                Ok(json!({ "handle": handle, "request": request }))
            }
            "idRelayRelease" => {
                self.relays.remove(&number(v, "relay")?);
                Ok(Value::Null)
            }
            "idCallDecode" => {
                let call = self
                    .calls
                    .get(&number(v, "call")?)
                    .ok_or_else(|| BindingError::argument("call is released or unknown"))?;
                let body = text(v, "body")?.as_bytes().to_vec();
                let status = u16::try_from(number(v, "status")?)
                    .map_err(|_| BindingError::argument("status must be an HTTP status"))?;
                let headers = v.get("headers").map_or_else(String::new, Value::to_string);
                parsed(call.decode(status, &headers, &body)?)
            }
            "idCallRelease" => {
                self.calls.remove(&number(v, "call")?);
                Ok(Value::Null)
            }
            _ => Err(BindingError::argument("unknown operation")),
        }
    }
}

/// `base` with the members of `extra` added.
fn merge(mut base: Value, extra: Value) -> Value {
    if let (Value::Object(base), Value::Object(extra)) = (&mut base, extra) {
        base.extend(extra);
    }
    base
}

/// The milestone a transaction is read under: the request's `configuration` (a relay's
/// `/network/configuration` body) or, without one, its `offline` rules with every switch of the
/// asset release on unless they say otherwise: what a history reader needs to read any
/// transaction a network has accepted.
fn read_facts(chain: &IdChainHandle, v: &Value) -> Result<MilestoneFacts> {
    match v.get("configuration") {
        Some(configuration) if !configuration.is_null() => {
            let mut relay = RelaySession::new(chain.profile(), &chain.chain().network().name)?;
            relay.accept_configuration(200, "", configuration.to_string().as_bytes())?;
            relay.milestone_facts()
        }
        _ => offline_facts(v.get("offline"), true),
    }
}

fn decode_transaction(chain: &IdChainHandle, v: &Value) -> Result<Signed> {
    Signed::decode_under(&bytes(v, "bytes")?, &read_facts(chain, v)?)
}

/// The milestone facts of an offline build or read, from `offline` (`{ assets, timeLocks, htlc,
/// swaps, timeLockMaxEntries, timeLockMinWholeUnits, htlcMinLockBlocks }`, each optional): with
/// `all_on_by_default` the three switches left out are on, so that a reader refuses nothing for
/// want of a milestone; a builder leaves them off unless the host asks.
fn offline_facts(offline: Option<&Value>, all_on_by_default: bool) -> Result<MilestoneFacts> {
    let empty = json!({});
    let offline = match offline {
        None | Some(Value::Null) => &empty,
        Some(offline) => offline,
    };
    let switch = |name: &str| -> Result<bool> {
        match offline.get(name) {
            None | Some(Value::Null) => Ok(all_on_by_default),
            Some(value) => value
                .as_bool()
                .ok_or_else(|| BindingError::argument(format!("{name} is true or false"))),
        }
    };
    let seedbed = SeedbedFeatures {
        assets: switch("assets")?,
        time_locks: switch("timeLocks")?,
        htlc: switch("htlc")?,
        swaps: switch("swaps")?,
    };
    let max_entries = match optional_number(offline, "timeLockMaxEntries")? {
        None => 256,
        Some(entries) => u16::try_from(entries)
            .map_err(|_| BindingError::argument("timeLockMaxEntries is out of range"))?,
    };
    Ok(MilestoneFacts {
        assets: seedbed.assets,
        seedbed,
        // The last slot of an 8-second block time, as the vectors' milestone has it.
        time_locks: seedbed.time_locks.then_some(TimeLockBounds {
            max_entries,
            last_slot: u32::MAX / 8,
        }),
        time_lock_min_entry_whole_units: match offline.get("timeLockMinWholeUnits") {
            None | Some(Value::Null) => None,
            Some(value) => Some(
                value
                    .as_u64()
                    .ok_or_else(|| BindingError::argument("timeLockMinWholeUnits is a number"))?,
            ),
        },
        htlc_min_lock_blocks: optional_number(offline, "htlcMinLockBlocks")?,
        // No offline minimum: a burn of ROOT is held to it where a checked configuration states it.
        burn_minimum: None,
        name_list_version: None,
    })
}

/// A builder for the checks a wallet makes before it builds: they read the network's rules and
/// not the key, so the sender and the nonce only have to be valid.
fn check_builder(chain: &IdChainHandle, v: &Value) -> Result<Builder> {
    transaction_builder(chain, v)
}

fn transaction_builder(chain: &IdChainHandle, v: &Value) -> Result<Builder> {
    let (sender, nonce) = (text(v, "sender")?, text(v, "nonce")?);
    let options = raw(v, "options")?;
    let Some(configuration) = v.get("configuration").filter(|value| !value.is_null()) else {
        if v.get("networkFees").is_some() {
            return Err(BindingError::argument(
                "network fees require a checked configuration",
            ));
        }
        // An offline build: the first milestone's rules and fees, or the asset release's when the
        // host says so.
        let offline = v.get("offline").filter(|value| !value.is_null());
        let fees = match offline.and_then(|offline| offline.get("assetFees")) {
            Some(Value::Bool(true)) => FeeScheduleHandle::first_milestone_with_asset_release()?,
            _ => FeeScheduleHandle::first_milestone(),
        };
        let builder = Builder::new(chain, &fees, sender, nonce, &options)?;
        return match offline {
            Some(offline) => builder.with_milestone(offline_facts(Some(offline), false)?),
            None => Ok(builder),
        };
    };

    let mut relay = RelaySession::new(chain.profile(), &chain.chain().network().name)?;
    relay.accept_configuration(200, "", configuration.to_string().as_bytes())?;
    let fees = match v.get("networkFees") {
        Some(answer) => FeeScheduleHandle::from_next_block_fees(&answer.to_string())?,
        None => relay.fee_schedule()?,
    };
    Builder::new(chain, &fees, sender, nonce, &options)?.with_milestone(relay.milestone_facts()?)
}

fn signed_transaction(signed: &Signed) -> Value {
    json!({
        "id": signed.id(),
        "bytes": hex_encode(&signed.bytes()),
    })
}
