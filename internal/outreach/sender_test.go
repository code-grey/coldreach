package outreach

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidateTestRecipientRejectsStartupDomainsAndInvalidEmails(t *testing.T) {
	blocked := []string{"signoz.io", "accuknox.com", "sarvam.ai"}

	cases := []struct {
		name      string
		recipient string
		wantErr   error
	}{
		{name: "empty", recipient: "", wantErr: ErrInvalidRecipient},
		{name: "malformed", recipient: "not-an-email", wantErr: ErrInvalidRecipient},
		{name: "exact startup domain", recipient: "pranay@signoz.io", wantErr: ErrDomainSafetyLocked},
		{name: "trailing dot rejected as invalid", recipient: "pranay@signoz.io.", wantErr: ErrInvalidRecipient},
		{name: "case insensitive domain", recipient: "Pranay@SIGNOZ.IO", wantErr: ErrDomainSafetyLocked},
		{name: "display name spoofing", recipient: `"Pranay Prateek" <pranay@accuknox.com>`, wantErr: ErrDomainSafetyLocked},
		{name: "quoted local-part mailto injection", recipient: "\"test@example.com?cc=pranay@signoz.io&x=\"@example.com", wantErr: ErrInvalidRecipient},
		{name: "quoted local-part comma smuggling", recipient: "\"a, pranay@signoz.io\"@example.com", wantErr: ErrInvalidRecipient},
		{name: "unicode homograph domain", recipient: "test@s\u0456gnoz.io", wantErr: ErrInvalidRecipient},
		{name: "subdomain of startup", recipient: "team@mail.accuknox.com", wantErr: ErrDomainSafetyLocked},
		{name: "uppercase whitespace subdomain", recipient: "  Team@Mail.AccuKnox.Com  ", wantErr: ErrDomainSafetyLocked},
		{name: "safe test address", recipient: "candidate.demo@gmail.com", wantErr: nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateTestRecipient(tc.recipient, blocked)
			if tc.wantErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("got error %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestBuildMIMEMessageAndMailtoSanitizeInjection(t *testing.T) {
	msg := BuildMIMEMessage("ColdReach <coldreach@localhost>\r\nBcc: evil@test.com", "user@example.com\r\nCc: x@y.com", "Hello\r\nSubject: Fake", "Line1\rLine2\nLine3", time.Unix(1700000000, 0).UTC())
	if strings.Contains(msg, "\r\nBcc: evil@test.com") || strings.Contains(msg, "\r\nCc: x@y.com") {
		t.Fatalf("MIME header injection not stripped: %q", msg)
	}
	if !strings.Contains(msg, "Line1\r\nLine2\r\nLine3") {
		t.Fatalf("expected standalone CR normalized to CRLF: %q", msg)
	}
	mailto := BuildMailtoURL("me?cc=pranay@signoz.io@example.com", "Hi", "Body")
	if strings.Contains(mailto, "?cc=pranay@signoz.io") {
		t.Fatalf("mailto injection leaked unescaped query param: %s", mailto)
	}
}

func TestSenderPreviewOnlyModeWithoutSMTP(t *testing.T) {
	s := Sender{} // SMTP_HOST unset
	res, err := s.Send(context.Background(), SendRequest{
		Recipient:      "me@example.com",
		Subject:        "SigNoz / Go — walwatch-ebpf",
		Body:           "Hi Pranay,\n\nSaw how SigNoz built OpenTelemetry ingestion in Go.",
		BlockedDomains: []string{"signoz.io"},
	})
	if err != nil {
		t.Fatalf("Send() failed: %v", err)
	}
	if res.DeliveryMode != "preview_only" {
		t.Fatalf("expected preview_only, got %q", res.DeliveryMode)
	}
	if res.Status != "test_sent" {
		t.Fatalf("expected test_sent, got %q", res.Status)
	}
	if !strings.Contains(res.MIMEPreview, "To: me@example.com") {
		t.Fatalf("unexpected MIME preview: %s", res.MIMEPreview)
	}
	if !strings.HasPrefix(res.MailtoURL, "mailto:me@example.com?") {
		t.Fatalf("unexpected mailto URL: %s", res.MailtoURL)
	}
}
