package outreach

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

var (
	ErrInvalidRecipient   = errors.New("test_recipient must be a valid email address")
	ErrDomainSafetyLocked = errors.New("recipient domain belongs to a real startup in the database and is safety-locked")
)

// SendRequest specifies a test outreach dispatch.
type SendRequest struct {
	Recipient      string
	Subject        string
	Body           string
	BlockedDomains []string
}

// SendResult captures delivery mode, MIME preview, and mailto URL.
type SendResult struct {
	Recipient    string `json:"recipient"`
	DeliveryMode string `json:"delivery_mode"`
	Status       string `json:"status"`
	MIMEPreview  string `json:"mime_preview"`
	MailtoURL    string `json:"mailto_url"`
}

// Item represents an outreach tracker row returned by API endpoints.
type Item struct {
	ID            int64  `json:"id"`
	DraftID       int64  `json:"draft_id"`
	FounderID     string `json:"founder_id"`
	FounderName   string `json:"founder_name,omitempty"`
	FounderRole   string `json:"founder_role,omitempty"`
	StartupName   string `json:"startup_name,omitempty"`
	StartupDomain string `json:"startup_domain,omitempty"`
	TestRecipient string `json:"test_recipient"`
	DeliveryMode  string `json:"delivery_mode"`
	Status        string `json:"status"`
	SentAt        string `json:"sent_at"`
	FollowupDueAt string `json:"followup_due_at"`
	Notes         string `json:"notes"`
	Subject       string `json:"subject,omitempty"`
	Body          string `json:"body,omitempty"`
}

// Sender enforces the hard domain safety lock and dispatches via SMTP or preview_only mode.
type Sender struct {
	SMTPHost string
	SMTPPort string
	SMTPFrom string
}

// ValidateTestRecipient verifies email syntax and rejects any domain present in startups.
func ValidateTestRecipient(rawEmail string, blockedDomains []string) (string, error) {
	trimmed := strings.TrimSpace(rawEmail)
	if trimmed == "" {
		return "", ErrInvalidRecipient
	}
	parsed, err := mail.ParseAddress(trimmed)
	if err != nil || parsed.Address == "" {
		return "", ErrInvalidRecipient
	}
	addr := strings.ToLower(strings.TrimSpace(parsed.Address))
	if strings.ContainsAny(addr, "\r\n") {
		return "", ErrInvalidRecipient
	}
	at := strings.LastIndex(addr, "@")
	if at <= 0 || at >= len(addr)-1 {
		return "", ErrInvalidRecipient
	}
	domain := strings.TrimSuffix(addr[at+1:], ".")
	if domain == "" || !strings.Contains(domain, ".") || strings.Contains(domain, "..") {
		return "", ErrInvalidRecipient
	}

	for _, blocked := range blockedDomains {
		b := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(blocked)), ".")
		if b == "" {
			continue
		}
		if domain == b || strings.HasSuffix(domain, "."+b) {
			return "", fmt.Errorf("%w (%s)", ErrDomainSafetyLocked, b)
		}
	}
	return addr, nil
}

// Send checks the hard safety lock, renders RFC-5322 MIME + mailto URL,
// and sends over net/smtp if SMTPHost is configured.
func (s Sender) Send(ctx context.Context, req SendRequest) (SendResult, error) {
	recipient, err := ValidateTestRecipient(req.Recipient, req.BlockedDomains)
	if err != nil {
		return SendResult{}, err
	}

	from := strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(s.SMTPFrom))
	if from == "" {
		from = "coldreach@localhost"
	}

	mimeMsg := BuildMIMEMessage(from, recipient, req.Subject, req.Body, time.Now().UTC())
	mailto := BuildMailtoURL(recipient, req.Subject, req.Body)

	mode := "preview_only"
	if strings.TrimSpace(s.SMTPHost) != "" {
		port := strings.TrimSpace(s.SMTPPort)
		if port == "" {
			port = "1025"
		}
		addr := net.JoinHostPort(strings.TrimSpace(s.SMTPHost), port)
		if err := sendSMTPWithTimeout(ctx, addr, strings.TrimSpace(s.SMTPHost), from, recipient, []byte(mimeMsg)); err != nil {
			return SendResult{}, fmt.Errorf("smtp send failed: %w", err)
		}
		mode = "smtp"
	}

	return SendResult{
		Recipient:    recipient,
		DeliveryMode: mode,
		Status:       "test_sent",
		MIMEPreview:  mimeMsg,
		MailtoURL:    mailto,
	}, nil
}

// BuildMIMEMessage constructs an RFC-5322 plain-text message.
func BuildMIMEMessage(from, to, subject, body string, now time.Time) string {
	cleanSubject := strings.NewReplacer("\r", "", "\n", " ").Replace(strings.TrimSpace(subject))
	cleanBody := strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n")
	cleanBody = strings.ReplaceAll(cleanBody, "\n", "\r\n")

	return fmt.Sprintf(
		"From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		from,
		to,
		cleanSubject,
		now.Format(time.RFC1123Z),
		cleanBody,
	)
}

// BuildMailtoURL constructs a prefilled mailto: link with %20-encoded spaces.
func BuildMailtoURL(to, subject, body string) string {
	q := url.Values{}
	q.Set("subject", strings.TrimSpace(subject))
	q.Set("body", strings.TrimSpace(body))
	encoded := strings.ReplaceAll(q.Encode(), "+", "%20")
	return fmt.Sprintf("mailto:%s?%s", to, encoded)
}

func sendSMTPWithTimeout(ctx context.Context, addr, host, from, to string, msg []byte) error {
	deadline := time.Now().Add(10 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(deadline)

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() { _ = client.Close() }()

	if err := client.Mail(from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}
