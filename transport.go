// Package mailbox captures rendered Laravel mail without delivering it.
package mailbox

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/mail"
)

var ErrRemoteAttachment = errors.New("mailbox: URL attachments are disabled")

type Attachment struct {
	Name        string
	ContentType string
	ContentID   string
	Data        []byte
}

// Capture owns the rendered message. BCC is envelope data and is absent from Raw.
type Capture struct {
	ID                   string
	From                 mail.Address
	To, CC, BCC, ReplyTo []mail.Address
	Subject, HTML, Text  string
	Headers, Tags        map[string]string
	Attachments          []Attachment `json:"-"`
	Raw                  []byte       `json:"-"`
}

// Sink must be safe for concurrent sends. Its error is returned to the caller.
type Sink func(context.Context, Capture) error

type Package struct{ sink Sink }

func New(sink Sink) *Package { return &Package{sink: sink} }

func (p *Package) Register(app *laravel.Registrar) error {
	if p.sink == nil {
		return errors.New("mailbox: missing capture sink")
	}
	env := app.Config().App.Env
	app.Mailer("mailbox", &Transport{sink: p.sink, enabled: env == config.Local || env == config.Testing})
	return nil
}

type Transport struct {
	sink    Sink
	enabled bool
}

var _ mail.Transport = (*Transport)(nil)

func (t *Transport) Send(ctx context.Context, email *mail.Email) error {
	if !t.enabled {
		return errors.New("mailbox: capture is limited to local and testing environments")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// MIME reads files and would fetch URL attachments. Check all sources first.
	attachments := make([]Attachment, 0, len(email.Attachments))
	for _, a := range email.Attachments {
		if a.URL() != "" {
			return ErrRemoteAttachment
		}
		attachments = append(attachments, Attachment{Name: a.Name(), ContentType: a.ContentType(), ContentID: a.ContentID()})
	}
	raw, err := email.MIME(ctx)
	if err != nil {
		return fmt.Errorf("mailbox: encode: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := extract(raw, attachments, email.HTML != ""); err != nil {
		return err
	}
	return t.sink(ctx, Capture{
		ID:          email.ID,
		From:        email.From,
		To:          slices.Clone(email.To),
		CC:          slices.Clone(email.CC),
		BCC:         slices.Clone(email.BCC),
		ReplyTo:     slices.Clone(email.ReplyTo),
		Subject:     email.Subject,
		HTML:        email.HTML,
		Text:        email.Text,
		Headers:     maps.Clone(email.Headers),
		Tags:        maps.Clone(email.Tags),
		Attachments: attachments,
		Raw:         raw,
	})
}
