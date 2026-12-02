package models

import (
	"math"
	"reflect"
	"testing"
)

func TestIssueKeysFromBranch(t *testing.T) {
	cases := map[string][]string{
		"feature/biz-277-home":        {"BIZ-277"},
		"feature/BIZ-12":              {"BIZ-12"},
		"biz-5-x":                     {"BIZ-5"},
		"feature/clt-3-fix/biz-9-sub": {"CLT-3", "BIZ-9"},
		"main":                        nil,
		"HEAD":                        nil,
		"":                            nil,
		"release-2026":                nil, // a release branch is not a ticket
		"feature/biz278":              nil,
		"feature/v2-x":                nil,
	}
	for branch, want := range cases {
		if got := IssueKeysFromBranch(branch); !reflect.DeepEqual(got, want) {
			t.Errorf("IssueKeysFromBranch(%q) = %v, want %v", branch, got, want)
		}
	}
}

func TestPriceFor(t *testing.T) {
	p, ok := PriceFor("claude-opus-5-5")
	if !ok || p.Input != 4 || p.Output != 20 || p.CacheRead != 0.20 {
		t.Fatalf("opus 5.5 = %+v %v", p, ok)
	}
	// The longest prefix wins: fable-5-1 is not priced as fable-5.
	f51, _ := PriceFor("claude-fable-5-1")
	f5, _ := PriceFor("claude-fable-5")
	if f51.CacheRead == f5.CacheRead {
		t.Fatalf("fable 5.1 cache read %v should differ from fable 5 %v", f51.CacheRead, f5.CacheRead)
	}
	// A dated or suffixed id still matches its family.
	if _, ok := PriceFor("claude-sonnet-4-5-20250929"); !ok {
		t.Fatal("dated sonnet id not priced")
	}
	for _, m := range []string{"", "<synthetic>", "gpt-5", "claude-unknown-9"} {
		if _, ok := PriceFor(m); ok {
			t.Errorf("PriceFor(%q) should be unknown", m)
		}
	}
}

func TestMessageCost(t *testing.T) {
	// Opus 5.5: input $4, output $20, cache read $0.20, 5m write $5, 1h write $8.
	m := SessionMessage{Model: "claude-opus-5-5", InputTokens: 1_000_000, OutputTokens: 1_000_000,
		CacheReadTokens: 1_000_000, CacheWrite5mTokens: 1_000_000, CacheWrite1hTokens: 1_000_000}
	if got := MessageCost(m); math.Abs(got-37.2) > 1e-9 {
		t.Fatalf("cost = %v, want 37.2", got)
	}
	if got := MessageCost(SessionMessage{Model: "claude-opus-5-5", CacheWrite5mTokens: 1_000_000}); math.Abs(got-5) > 1e-9 {
		t.Fatalf("5m write = %v, want 5", got)
	}
	if got := MessageCost(SessionMessage{Model: "claude-opus-5-5", CacheWrite1hTokens: 1_000_000}); math.Abs(got-8) > 1e-9 {
		t.Fatalf("1h write = %v, want 8", got)
	}
	if got := MessageCost(SessionMessage{Model: "mystery", InputTokens: 5_000_000}); got != 0 {
		t.Fatalf("unknown model cost = %v, want 0", got)
	}
	u := SessionUsage{InputTokens: 1, OutputTokens: 2, CacheReadTokens: 3, CacheWriteTokens: 4}
	if got := u.Tokens(); got != 10 {
		t.Fatalf("tokens = %d", got)
	}
}

// The non-Claude rows are keyed `provider/model` and were checked against the
// cost OpenCode recorded for the same tokens. Reasoning counts as output.
func TestOpencodeModelPrices(t *testing.T) {
	for _, c := range []struct {
		model     string
		in, out   int64
		reasoning int64
		cacheRead int64
		want      float64
	}{
		{"deepseek/deepseek-flash", 2_656_947, 976_961, 822_555, 544_382_208, 3.1114},
		{"deepseek/deepseek-v4-pro", 691_221, 61_857, 243_837, 45_419_008, 2.0607},
		{"zro/deepseek-v4.1-flash", 134_101, 2_690, 1_182, 507_904, 0.0496},
	} {
		m := SessionMessage{Model: c.model, InputTokens: c.in, OutputTokens: c.out + c.reasoning, CacheReadTokens: c.cacheRead}
		if got := MessageCost(m); math.Abs(got-c.want) > 1e-4 {
			t.Errorf("%s = %.4f, want %.4f (OpenCode recorded it)", c.model, got, c.want)
		}
	}
	// A model a plan includes, with a row, is priced at the model's published
	// rate: the plan's own $0 is not a price.
	plan := SessionMessage{Model: "opencode-go/deepseek-v4.1-flash", InputTokens: 97_946_975,
		OutputTokens: 26_655_657, CacheReadTokens: 8_753_694_142}
	if got := MessageCost(plan); math.Abs(got-56.9465) > 1e-4 {
		t.Fatalf("plan model cost = %.4f, want 56.9465", got)
	}
	// A model with no row is still free: `-free` variants are not a listed
	// model by prefix, they carry their own id.
	free := SessionMessage{Model: "opencode/space-bunny-free", InputTokens: 21_835_556, CacheReadTokens: 930_898_436}
	if got := MessageCost(free); got != 0 {
		t.Fatalf("unlisted model cost = %v, want 0", got)
	}
}
