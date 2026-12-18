package mailbox

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/mail"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

//go:embed dist
var assets embed.FS

//go:embed dashboard.html
var shell string

// Local registers SQLite capture and mounts the inbox only for APP_ENV=local.
type Local struct{}

func (Local) Register(app *laravel.Registrar) error {
	cfg := app.Config().App
	filename := "inbox.sqlite"
	if cfg.Env == config.Testing {
		filename = "testing.sqlite"
	}
	path := app.Env().String("MAILBOX_DATABASE", cfg.StoragePath("app", "mailbox", filename))
	inbox := SQLite(path)
	if err := New(inbox.Put).Register(app); err != nil {
		return err
	}
	if cfg.Env != config.Local {
		return nil
	}
	files, err := fs.Sub(assets, "dist")
	if err != nil {
		return err
	}
	app.Assets("mailbox", files)
	app.Web(func(route *routing.Router, _ *config.Config) {
		route.Get("/mailbox", inbox.index)
		route.Get("/mailbox/messages/{id}/attachments", inbox.files)
		route.Get("/mailbox/attachments/{id}/inline", inbox.file(true))
		route.Get("/mailbox/attachments/{id}/download", inbox.file(false))
		route.Post("/mailbox/test-email", protect(inbox.sample))
		route.Post("/mailbox/messages/{id}/seen", protect(inbox.seen))
		route.Delete("/mailbox/messages/{id}", protect(inbox.remove))
		route.Delete("/mailbox/messages", protect(inbox.clear))
	})
	return nil
}

type object = map[string]any

func private(r *web.Response) *web.Response {
	return r.WithHeader("Cache-Control", "private, no-store").WithHeader("X-Content-Type-Options", "nosniff")
}

func protect(handler func(*web.Request) *web.Response) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		token := r.Session().Token()
		if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(r.Header.Get("X-CSRF-TOKEN"))) != 1 {
			return web.Abort(403)
		}
		return handler(r)
	}
}

func (i *Inbox) index(r *web.Request) *web.Response {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	page = min(100000000, max(1, page))
	per, _ := strconv.Atoi(q.Get("per_page"))
	if per == 0 {
		per = 20
	}
	per = min(100, max(1, per))
	search := strings.TrimSpace(q.Get("search"))
	data, err := i.list(r, page, per, search)
	if err != nil {
		return web.Fail(err)
	}
	data["csrfToken"] = r.Session().Token()
	var response *web.Response
	if r.WantsJSON() {
		response = web.JSON(data)
	} else {
		// encoding/json escapes HTML delimiters, including a closing script tag.
		encoded, err := json.Marshal(data)
		if err != nil {
			return web.Fail(err)
		}
		response = web.HTML(strings.Replace(shell, "__DATA__", string(encoded), 1))
	}
	return private(response).WithHeader("Vary", "Accept").WithHeader("X-Frame-Options", "DENY")
}

var cidSrc = regexp.MustCompile(`(?i)(<img\b[^>]*?\ssrc\s*=\s*["'])cid:([^"']+)(["'])`)

func rewrite(html string, files []fileInfo) string {
	urls := map[string]string{}
	for _, a := range files {
		if a.CID != nil {
			urls[*a.CID] = a.InlineURL
		}
	}
	return cidSrc.ReplaceAllStringFunc(html, func(src string) string {
		m := cidSrc.FindStringSubmatch(src)
		if url, ok := urls[m[2]]; ok {
			return m[1] + url + m[3]
		}
		return src
	})
}

type fileInfo struct {
	fileSummary
	CID *string `json:"cid"`
}

type fileSummary struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	Mime        string `json:"mime_type"`
	Size        int    `json:"size"`
	Inline      bool   `json:"is_inline"`
	DownloadURL string `json:"download_url"`
	InlineURL   string `json:"inline_url"`
}

//go:embed files.sql
var filesSQL string

func decodeFiles(encoded string) ([]fileInfo, error) {
	var files []fileInfo
	if err := json.Unmarshal([]byte(encoded), &files); err != nil {
		return nil, err
	}
	for j := range files {
		f := &files[j]
		f.Inline = f.CID != nil
		base := "/mailbox/attachments/" + f.ID
		f.DownloadURL = base + "/download"
		f.InlineURL = base + "/inline"
	}
	return files, nil
}

func (i *Inbox) list(ctx context.Context, page, per int, search string) (object, error) {
	db, err := i.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	needle := strings.ToLower(search)
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM messages WHERE instr(search,?)>0", needle).Scan(&count); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT snapshot,raw,created_at,seen_at,unixepoch(created_at),(`+filesSQL+`)
        FROM messages m WHERE instr(search,?)>0 ORDER BY seq DESC LIMIT ? OFFSET ?`, needle, per, (page-1)*per)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []object{}
	var latest *int64
	for rows.Next() {
		var c Capture
		var snapshot []byte
		var raw, created, encoded string
		var seen *string
		var ts int64
		if err = rows.Scan(&snapshot, &raw, &created, &seen, &ts, &encoded); err != nil {
			return nil, err
		}
		if latest == nil {
			latest = &ts
		}
		if err = json.Unmarshal(snapshot, &c); err != nil {
			return nil, err
		}
		files, err := decodeFiles(encoded)
		if err != nil {
			return nil, err
		}
		addresses := []string{}
		for _, a := range c.To {
			addresses = append(addresses, a.Email)
		}
		if c.Subject == "" {
			c.Subject = "(No subject)"
		}
		summaries := make([]fileSummary, len(files))
		for i, f := range files {
			summaries[i] = f.fileSummary
		}
		items = append(items, object{
			"id": c.ID, "subject": c.Subject, "from": c.From.Email, "to": addresses,
			"created_at": created, "seen_at": seen, "html_body": rewrite(c.HTML, files),
			"text_body": c.Text, "raw_body": raw, "attachments": summaries,
		})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return object{
		"messages": items,
		"pagination": object{
			"total": count, "per_page": per, "current_page": page,
			"has_more": page*per < count, "latest_timestamp": latest,
		},
		"polling": object{"enabled": true, "interval": 5000},
		"search":  search, "mailboxPrefix": "mailbox", "title": "Mailbox for Laravel",
		"subtitle": "Capture and view emails in your Laravel application",
	}, nil
}

func (i *Inbox) files(r *web.Request) *web.Response {
	db, err := i.open(r)
	if err != nil {
		return web.Fail(err)
	}
	defer db.Close()
	var encoded string
	err = db.QueryRowContext(r, "SELECT ("+filesSQL+") FROM messages m WHERE m.id=?", r.PathValue("id")).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return private(web.JSON(object{"attachments": []fileInfo{}}))
	}
	if err != nil {
		return web.Fail(err)
	}
	files, err := decodeFiles(encoded)
	if err != nil {
		return web.Fail(err)
	}
	return private(web.JSON(object{"attachments": files}))
}

func (i *Inbox) file(inline bool) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		db, err := i.open(r)
		if err != nil {
			return web.Fail(err)
		}
		defer db.Close()
		var name, kind string
		var data []byte
		err = db.QueryRowContext(r, "SELECT filename,mime_type,data FROM attachments WHERE id=?", r.PathValue("id")).Scan(&name, &kind, &data)
		if errors.Is(err, sql.ErrNoRows) {
			return web.Abort(404)
		}
		if err != nil {
			return web.Fail(err)
		}
		disposition := "attachment"
		detected := http.DetectContentType(data)
		if inline && detected == kind && (kind == "image/png" || kind == "image/jpeg" || kind == "image/gif" || kind == "image/webp") {
			disposition = "inline"
		} else if inline {
			kind = "application/octet-stream"
		}
		name = strings.Map(func(c rune) rune {
			if c < 32 || c == 127 || c == '/' || c == '\\' {
				return '_'
			}
			return c
		}, name)
		return private(web.Text(string(data))).
			WithHeader("Content-Type", kind).
			WithHeader("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name})).
			WithHeader("Content-Security-Policy", "default-src 'none'; sandbox")
	}
}

func (i *Inbox) seen(r *web.Request) *web.Response {
	db, err := i.open(r)
	if err != nil {
		return web.Fail(err)
	}
	defer db.Close()
	id := r.PathValue("id")
	var seen string
	err = db.QueryRowContext(r, "UPDATE messages SET seen_at=coalesce(seen_at,strftime('%Y-%m-%dT%H:%M:%fZ','now')) WHERE id=? RETURNING seen_at", id).Scan(&seen)
	if errors.Is(err, sql.ErrNoRows) {
		return private(web.JSON(object{"message": "Message not found."}).WithStatus(404))
	}
	if err != nil {
		return web.Fail(err)
	}
	return private(web.JSON(object{"id": id, "seen_at": seen}))
}

func (i *Inbox) remove(r *web.Request) *web.Response { return i.erase(r, true) }
func (i *Inbox) clear(r *web.Request) *web.Response  { return i.erase(r, false) }
func (i *Inbox) erase(r *web.Request, one bool) *web.Response {
	db, err := i.open(r)
	if err != nil {
		return web.Fail(err)
	}
	defer db.Close()
	result, err := db.ExecContext(r, "DELETE FROM messages WHERE ? OR id=?", !one, r.PathValue("id"))
	if err != nil {
		return web.Fail(err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return web.Fail(err)
	} else if one && n == 0 {
		return private(web.JSON(object{
			"status": "error", "title": "Message not found.",
			"description": "The message you are trying to delete does not exist.",
		}).WithStatus(404))
	}
	if one {
		return private(web.JSON(object{
			"status": "success", "title": "Message deleted.",
			"description": "The message has been successfully deleted.",
		}))
	}
	return private(web.JSON(object{
		"status": "success", "title": "Mailbox cleared.",
		"description": "All messages have been successfully deleted.",
	}))
}

func (i *Inbox) sample(r *web.Request) *web.Response {
	email, err := mail.Render(r, mail.Message{
		From:    mail.Addr("hello@example.com"),
		To:      []mail.Address{mail.Addr("recipient@example.com")},
		Subject: "Test Mailbox for Laravel",
		Text:    "Hello from Mailbox for Laravel. This is a test email.",
		HTML:    "<h1>Hello from Mailbox for Laravel</h1><p>This is a test email.</p>",
	})
	if err != nil {
		return web.Fail(err)
	}
	t := Transport{sink: i.Put, enabled: true}
	if err = t.Send(r, email); err != nil {
		return web.Fail(err)
	}
	return private(web.JSON(object{"status": "stored", "key": email.ID}))
}
