package iceroot

import (
	"strings"
	"testing"
)

// The node names the asset of every amount, ROOT as 64 zeros. An amount without the id is an answer
// that cannot be read: its symbol alone does not say which asset it is, and it is not ROOT.
func TestAnAmountThatDoesNotNameItsAssetIsRefused(t *testing.T) {
	ctx := t.Context()
	chain := idChain(t, testSDK(t), "iceroot-devnet", idGenesis)
	id := strings.Repeat("a1", 32)
	for _, kind := range []string{"TIME_LOCK_CLAIM", "HTLC_CLAIM", "HTLC_REFUND"} {
		for _, asset := range []string{id, rootAsset, ""} {
			row := historyTransaction(t, "sealed")
			account := row.Metadata.Sender
			row.Metadata.TypeName = kind
			row.Metadata.Body = []byte(`{"asset_id":"` + id + `","lock_id":"` + id + `","lock_ids":["` + id + `"]}`)
			credit := nodeOp(kind, account, "3000000", asset, id)
			credit.Amount.Currency.Metadata.AssetID = asset
			row.Operations = []IDNodeOperation{credit}
			activity, err := chain.NodeActivity(ctx, row, nil, "")
			if asset == "" {
				if errorCode(err) != "BadResponse" {
					t.Errorf("%s: 3000000 units of GLD without an asset id gave %+v %v, want BadResponse", kind, activity.Lines, err)
				}
				if lines := (IDActivity{Kind: strings.ToLower(strings.ReplaceAll(kind, "_", "-")), Lines: []IDActivityLine{{Role: "lock", Note: id}}}).WithNodeOperations(row.Operations).Lines; len(lines) != 1 || lines[0].Amount != "" {
					t.Errorf("%s: WithNodeOperations filled in %+v", kind, lines)
				}
				continue
			}
			if err != nil || !hasLine(activity, "lock", account, asset, "3000000") {
				t.Errorf("%s: %+v %v", kind, activity.Lines, err)
			}
		}
	}
}
