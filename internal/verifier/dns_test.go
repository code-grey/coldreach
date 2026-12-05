package verifier

import (
	"context"
	"errors"
	"net"
	"reflect"
	"testing"
)

type mockResolver struct {
	mx  map[string][]*net.MX
	txt map[string][]string
}

func (m mockResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if recs, ok := m.mx[name]; ok {
		return recs, nil
	}
	return nil, errors.New("no mx")
}

func (m mockResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if recs, ok := m.txt[name]; ok {
		return recs, nil
	}
	return nil, errors.New("no txt")
}

type mockProber struct {
	status string
}

func (p mockProber) Probe(_ context.Context, _, _ string) string {
	return p.status
}

func TestGenerateEmailPatterns(t *testing.T) {
	got := GenerateEmailPatterns("Pranay Prateek", "signoz.io")
	want := []string{
		"pranay@signoz.io",
		"pranay.prateek@signoz.io",
		"p.prateek@signoz.io",
		"pranayp@signoz.io",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GenerateEmailPatterns() = %v, want %v", got, want)
	}
}

func TestVerifyDomainMXSPFDMARCAndDeepFallback(t *testing.T) {
	v := NewWithDeps(
		mockResolver{
			mx: map[string][]*net.MX{
				"signoz.io": {
					{Host: "alt1.aspmx.l.google.com.", Pref: 5},
					{Host: "aspmx.l.google.com.", Pref: 1},
				},
			},
			txt: map[string][]string{
				"signoz.io":        {"v=spf1 include:_spf.google.com ~all"},
				"_dmarc.signoz.io": {"v=DMARC1; p=quarantine;"},
			},
		},
		mockProber{status: "port_25_blocked"},
	)

	res := v.Verify(context.Background(), VerifyRequest{
		FounderID:   "f_signoz_pranay",
		FounderName: "Pranay Prateek",
		Domain:      "signoz.io",
		DeepProbe:   true,
	})

	if res.MXProvider != "Google Workspace" {
		t.Fatalf("expected Google Workspace, got %q", res.MXProvider)
	}
	if !res.SPF || !res.DMARC {
		t.Fatalf("expected SPF and DMARC true, got spf=%v dmarc=%v", res.SPF, res.DMARC)
	}
	if res.SMTPProbe != "port_25_blocked" {
		t.Fatalf("expected port_25_blocked, got %q", res.SMTPProbe)
	}
	if res.Confidence != "mx_verified_pattern" {
		t.Fatalf("expected mx_verified_pattern, got %q", res.Confidence)
	}
}
