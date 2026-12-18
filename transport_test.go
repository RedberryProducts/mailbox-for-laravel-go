package mailbox_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	mailbox "github.com/RedberryProducts/mailbox-for-laravel-go"
	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
)

func order() mail.Message {
	return mail.Message{
		From:        mail.Addr("shop@example.test"),
		To:          []mail.Address{mail.Addr("buyer@example.test")},
		BCC:         []mail.Address{mail.Addr("audit@example.test")},
		Subject:     "Order #42",
		HTML:        `<p>Order #42</p><img src="cid:logo">`,
		Text:        "Order #42",
		Attachments: []mail.Attachment{mail.AttachData([]byte("invoice"), "ანგარიში.pdf").WithMime("application/pdf")},
		Inline:      map[string]mail.Attachment{"logo": mail.AttachData([]byte("logo"), "logo.png").WithMime("image/png")},
	}
}

func boot(t *testing.T, p laravel.Package) context.Context {
	t.Helper()
	return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{p}},
		laraveltest.Env(map[string]string{"APP_ENV": "testing", "MAIL_MAILER": "mailbox"})).Context()
}

func TestCaptureRenderedOrder(t *testing.T) {
	var got []mailbox.Capture
	pkg := mailbox.New(func(_ context.Context, c mailbox.Capture) error { got = append(got, c); return nil })
	for i := 1; i <= 2; i++ {
		ctx := boot(t, pkg)
		if err := mail.Send(ctx, order()); err != nil {
			t.Fatal(err)
		}
		if err := mail.Use("log").Send(ctx, order()); err != nil {
			t.Fatal(err)
		}
		if len(got) != i {
			t.Fatalf("captured %d, want %d", len(got), i)
		}
		c := got[i-1]
		if c.ID == "" || c.Subject != "Order #42" ||
			c.From.Email != "shop@example.test" || len(c.To) != 1 || c.To[0].Email != "buyer@example.test" ||
			len(c.BCC) != 1 || c.BCC[0].Email != "audit@example.test" ||
			c.Text != "Order #42" || !strings.Contains(c.HTML, "cid:logo") {
			t.Fatal("missing envelope or rendered body")
		}
		if !bytes.Contains(bytes.ToLower(c.Raw), []byte("content-id: <logo>")) || bytes.Contains(c.Raw, []byte("audit@example.test")) {
			t.Fatal("invalid MIME or exposed Bcc")
		}
		if !slices.ContainsFunc(c.Attachments, func(a mailbox.Attachment) bool {
			return a.Name == "ანგარიში.pdf" && a.ContentType == "application/pdf"
		}) || len(c.Attachments) != 2 {
			t.Fatal("missing attachment metadata")
		}
	}
}

func TestSinkErrorAndRemoteAttachment(t *testing.T) {
	failed := errors.New("capture failed")
	calls := 0
	ctx := boot(t, mailbox.New(func(context.Context, mailbox.Capture) error { calls++; return failed }))
	if err := mail.Send(ctx, order()); !errors.Is(err, failed) {
		t.Fatalf("sink error lost: %v", err)
	}
	m := order()
	m.Attachments = []mail.Attachment{mail.AttachURL("https://example.invalid/a.pdf")}
	if err := mail.Send(ctx, m); !errors.Is(err, mailbox.ErrRemoteAttachment) || calls != 1 {
		t.Fatalf("unexpected capture or URL error: %v", err)
	}
}
