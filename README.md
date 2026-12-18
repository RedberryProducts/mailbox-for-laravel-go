# Mailbox for Laravel Go

Capture outgoing mail in a local SQLite inbox. Inspect HTML, plain text, raw MIME, attachments and inline images at `/mailbox`. Mailbox never forwards the messages it captures.

Experimental. Tested with Laravel Go v0.4.0. Requires Go 1.27+. The API and storage format may change.

## Quick start

Add the module to a Laravel Go application.

```sh
go get github.com/RedberryProducts/mailbox-for-laravel-go@main
```

Import `mailbox "github.com/RedberryProducts/mailbox-for-laravel-go"` in `bootstrap/app.go`. Add the provider to the existing `laravel.Options` in `Options()`.

```go
Packages: []laravel.Package{mailbox.Local{}},
```

Set these values in your local application environment.

```dotenv
APP_ENV=local
MAIL_MAILER=mailbox
```

Restart the application and any queue workers. Open `/mailbox` on the local server and use the test email button. Only messages sent through the Mailbox mailer are captured. A worker records queued mail when it runs the job.

## Storage and access

- Keep the server on loopback. Anyone who can reach the local dashboard can read its mail. Routes and assets are registered only in local mode.
- The default inbox is `storage/app/mailbox/inbox.sqlite`. In testing mode captures go to `testing.sqlite` alongside it. Other environments reject capture. Use an absolute `MAILBOX_DATABASE` path to override the default. Workers must share the same file. Give parallel tests separate files.
- SQLite holds private envelope addresses, including Bcc, as well as message and attachment bytes. Bcc is omitted from the dashboard. Clear the inbox manually when finished. Existing message IDs are updated transactionally.
- Only recognized raster images are shown inline. Remote attachment URLs are rejected. No automatic pruning, forwarding, shared staging access or external database drivers are included.
- For a custom capture callback without the dashboard, register `mailbox.New(sink)` instead.

## Tests

```sh
go vet ./...
go test -race ./...
```

The embedded Vue dashboard is the [Mailbox for Laravel v3.0.0 build](https://github.com/RedberryProducts/mailbox-for-laravel/tree/v3.0.0/public/vendor/mailbox). See [the dashboard license](DASHBOARD-LICENSE.md). Serving the dashboard requires no Node or PHP process. Its stylesheet references the Inter font at rsms.me.
