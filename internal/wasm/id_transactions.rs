//! Transaction and authorization drafts for the Go host. Encoding and signing use the shared SDK
//! bindings. Drafts and the keys that sign them stay in the same session.

use iceroot_sdk_bindings::id::api::Session as RelaySession;
use iceroot_sdk_bindings::id::build::{Authorization, Builder, Signed};
use iceroot_sdk_bindings::id::chain::{FeeScheduleHandle, IdChainHandle};
use iceroot_sdk_bindings::id::hex_encode;
use iceroot_sdk_bindings::id::keys::IdKey;
use iceroot_sdk_bindings::{BindingError, Result};
use serde_json::{Value, json};

use crate::dispatch::{field, number, parsed, raw, text};

use super::IdState;

impl IdState {
    pub(super) fn transaction_call(&mut self, op: &str, v: &Value) -> Result<Value> {
        match op {
            "idAddressText" => Ok(json!(self.chain(v)?.address_text(text(v, "address")?)?)),
            "idDraftTransfer"
            | "idDraftAssetTransfer"
            | "idDraftBurn"
            | "idDraftVote"
            | "idDraftNameRegister"
            | "idDraftNameClaim" => self.build_transaction(op, v),
            "idDraftSign" | "idDraftAttach" => {
                let draft = self
                    .drafts
                    .get(&number(v, "draft")?)
                    .ok_or_else(|| BindingError::argument("draft is released or unknown"))?;
                let signed = if op == "idDraftSign" {
                    draft.sign(&self.signing_keys(v)?)?
                } else {
                    draft.attach(&raw(v, "witnesses")?)?
                };
                Ok(signed_transaction(&signed))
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
            _ => Err(BindingError::argument("unknown operation")),
        }
    }

    fn build_transaction(&mut self, op: &str, v: &Value) -> Result<Value> {
        let chain = self.chain(v)?;
        let builder = transaction_builder(chain, v)?;
        let draft = match op {
            "idDraftTransfer" => builder.transfer(&raw(v, "outputs")?)?,
            "idDraftAssetTransfer" => {
                builder.transfer_asset(text(v, "asset")?, &raw(v, "outputs")?)?
            }
            "idDraftBurn" => builder.burn(text(v, "amount")?)?,
            "idDraftVote" => builder.vote(&raw(v, "entries")?)?,
            "idDraftNameRegister" => builder.name_register(text(v, "name")?)?,
            "idDraftNameClaim" => builder.name_claim(
                &Authorization::from_json(chain, &raw(v, "authorization")?)?,
                text(v, "holderNonceNow")?,
                text(v, "nextHeight")?,
            )?,
            _ => return Err(BindingError::argument("unknown operation")),
        };
        let preview = parsed(draft.preview(chain.hrp().as_str())?)?;
        let id = self.handle()?;
        let response = json!({
            "handle": id,
            "id": draft.id(),
            "preview": preview,
            "unsignedBytes": hex_encode(&draft.unsigned_bytes()?),
            "signingPayload": hex_encode(&draft.signing_payload()),
        });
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
}

fn transaction_builder(chain: &IdChainHandle, v: &Value) -> Result<Builder> {
    let (sender, nonce) = (text(v, "sender")?, text(v, "nonce")?);
    let options = raw(v, "options")?;
    let Some(configuration) = v.get("configuration") else {
        if v.get("networkFees").is_some() {
            return Err(BindingError::argument(
                "network fees require a checked configuration",
            ));
        }
        return Builder::new(
            chain,
            &FeeScheduleHandle::first_milestone(),
            sender,
            nonce,
            &options,
        );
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
