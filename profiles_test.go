package iceroot

import (
	"context"
	"testing"
)

func TestNetworkPresets(t *testing.T) {
	presets := NetworkPresets()
	devnet, err := presets["devnet"].Profile()
	if err != nil {
		t.Fatal(err)
	}
	if devnet.Chain != (ChainIdentity{ChainID: "27668", Hrp: "tice"}) ||
		len(devnet.API.Relays) != 1 || devnet.API.Relays[0] != "http://api-devnet.iceroot.com:27669/api" ||
		devnet.API.Indexer != "http://api-devnet.iceroot.com:27670/api" {
		t.Fatalf("devnet = %+v", devnet)
	}
	for _, want := range []struct{ id, base, chain, prefix string }{
		{"testnet", "https://api-testnet.iceroot.com", "17668", "tice"},
		{"mainnet", "https://api-mainnet.iceroot.com", "7668", "ice"},
	} {
		t.Run(want.id, func(t *testing.T) {
			preset := presets[want.id]
			if preset.BaseURL != want.base || preset.Chain.ChainID != want.chain || preset.Chain.Hrp != want.prefix ||
				preset.Relay != (PresetEndpoint{}) || preset.Indexer != (PresetEndpoint{}) {
				t.Fatalf("preset = %+v", preset)
			}
			if _, err := preset.Profile(); errorCode(err) != "InvalidProfile" {
				t.Fatalf("Profile = %v", err)
			}
		})
	}
	ctx := context.Background()
	s, err := New(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })
	chain, err := s.LoadIDChain(ctx, devnet, idNetwork(t, "iceroot-devnet", idGenesis))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = chain.Release(ctx) })
	devnet.Chain.ChainID = "17668"
	if _, err := s.LoadIDChain(ctx, devnet, idNetwork(t, "iceroot-devnet", idGenesis)); errorCode(err) != "ChainMismatch" {
		t.Fatalf("mismatched chain = %v", err)
	}
}
