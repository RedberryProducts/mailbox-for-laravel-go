package mailbox

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"strings"
)

// Go's MIME encoder reads file-backed attachments. Reuse that exact snapshot,
// even if a file is replaced or removed immediately after encoding.
func extract(raw []byte, attachments []Attachment, html bool) error {
	if len(attachments) == 0 {
		return nil
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	// The mailer puts related parts before ordinary attachments.
	order := make([]int, 0, len(attachments))
	for _, inline := range []bool{true, false} {
		for j, a := range attachments {
			if (html && a.ContentID != "") == inline {
				order = append(order, j)
			}
		}
	}
	var walk func(textproto.MIMEHeader, io.Reader) error
	walk = func(h textproto.MIMEHeader, body io.Reader) error {
		kind, params, err := mime.ParseMediaType(h.Get("Content-Type"))
		if err != nil {
			return err
		}
		if h.Get("Content-Disposition") != "" {
			if len(order) == 0 {
				return fmt.Errorf("mailbox: unexpected attachment")
			}
			if strings.EqualFold(h.Get("Content-Transfer-Encoding"), "base64") {
				body = base64.NewDecoder(base64.StdEncoding, body)
			}
			data, err := io.ReadAll(body)
			if err != nil {
				return err
			}
			attachments[order[0]].Data = data
			order = order[1:]
			return nil
		}
		if strings.HasPrefix(kind, "multipart/") {
			reader := multipart.NewReader(body, params["boundary"])
			for {
				part, err := reader.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					return err
				}
				if err = walk(part.Header, part); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err = walk(textproto.MIMEHeader(msg.Header), msg.Body); err != nil {
		return err
	}
	if len(order) > 0 {
		return fmt.Errorf("mailbox: missing encoded attachment")
	}
	return nil
}
