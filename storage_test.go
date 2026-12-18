package mailbox_test

import (
	"bytes"
	"context"
	"path/filepath"
	"sync"
	"testing"

	mailbox "github.com/RedberryProducts/mailbox-for-laravel-go"
	"go.laravel.com/mail"
)

func TestAtomicCapture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "inbox.sqlite")
	db := mailbox.SQLite(path)
	ctx := boot(t, mailbox.New(db.Put))
	sample, err := mail.Render(ctx, order())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := mail.Use("mailbox").SendEmail(ctx, sample); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	rows, err := mailbox.SQLite(path).Messages(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected one durable capture: count=%d err=%v", len(rows), err)
	}
	c := rows[0]
	if c.ID != sample.ID || len(c.BCC) != 1 || len(c.Attachments) != 2 || !bytes.Equal(c.Attachments[0].Data, []byte("invoice")) {
		t.Fatal("incomplete capture")
	}
	c.Attachments[1].Data = nil
	if err := db.Put(ctx, c); err == nil {
		t.Fatal("missing attachment data should roll back")
	}
	rows, err = db.Messages(ctx)
	if err != nil || len(rows) != 1 || len(rows[0].Attachments) != 2 || string(rows[0].Attachments[1].Data) != "logo" {
		t.Fatal("rollback lost previous attachment")
	}
	c.Attachments = nil
	if err := db.Put(ctx, c); err != nil {
		t.Fatal(err)
	}
	rows, err = db.Messages(ctx)
	if err != nil || len(rows) != 1 || len(rows[0].Attachments) != 0 {
		t.Fatal("stale attachments remained")
	}
}
