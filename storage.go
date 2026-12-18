package mailbox

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

type Inbox struct{ path string }

func SQLite(path string) *Inbox { return &Inbox{path: path} }

// Each operation uses one connection with its own foreign-key and lock settings.
// App and worker processes coordinate through SQLite, never a global handle.
func (i *Inbox) open(ctx context.Context) (*sql.DB, error) {
	path, err := filepath.Abs(i.path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (i *Inbox) Put(ctx context.Context, c Capture) error {
	snapshot, err := json.Marshal(c)
	if err != nil {
		return err
	}
	fields := []string{c.Subject, c.From.String(), c.HTML, c.Text}
	for _, a := range c.To {
		fields = append(fields, a.String())
	}
	search := strings.ToLower(strings.Join(fields, "\n"))
	db, err := i.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO messages(id,snapshot,raw,search) VALUES(?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET snapshot=excluded.snapshot,raw=excluded.raw,search=excluded.search`, c.ID, string(snapshot), c.Raw, search)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM attachments WHERE message_id=?", c.ID); err != nil {
		return err
	}
	for _, a := range c.Attachments {
		if a.Data == nil {
			return errors.New("mailbox: missing attachment bytes")
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO attachments(message_id,filename,mime_type,cid,data) VALUES(?,?,?,?,?)", c.ID, a.Name, a.ContentType, a.ContentID, a.Data)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Messages is for private test assertions. The HTTP projection excludes Bcc.
func (i *Inbox) Messages(ctx context.Context) ([]Capture, error) {
	db, err := i.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT m.snapshot,m.raw,a.filename,a.mime_type,a.cid,a.data FROM messages m
 LEFT JOIN attachments a ON a.message_id=m.id ORDER BY m.seq DESC,a.rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Capture
	for rows.Next() {
		var snapshot, raw, data []byte
		var name, kind, cid sql.NullString
		if err := rows.Scan(&snapshot, &raw, &name, &kind, &cid, &data); err != nil {
			return nil, err
		}
		var c Capture
		if err := json.Unmarshal(snapshot, &c); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != c.ID {
			c.Raw = raw
			out = append(out, c)
		}
		if name.Valid {
			last := &out[len(out)-1]
			last.Attachments = append(last.Attachments, Attachment{Name: name.String, ContentType: kind.String, ContentID: cid.String, Data: data})
		}
	}
	return out, rows.Err()
}
