// Package emailjobs stores durable, tenant-scoped export delivery jobs.
package emailjobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/email"
)

const maxAttachmentBytes = 12 << 20

var ErrNotFound = errors.New("email job not found")

type Job struct {
	ID          string
	Site        string
	Actor       string
	Recipient   string
	Subject     string
	Body        string
	Filename    string
	ContentType string
	Data        []byte
	Status      string
	ErrorCode   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Store struct {
	db      *sql.DB
	dialect db.Dialect
}

func NewStore(database *sql.DB, dialect db.Dialect) (*Store, error) {
	if database == nil || dialect == nil {
		return nil, errors.New("email job store requires database and dialect")
	}
	return &Store{db: database, dialect: dialect}, nil
}

func (s *Store) EnsureSchema(ctx context.Context) error {
	if s == nil {
		return errors.New("email job store is nil")
	}
	var ddl string
	switch strings.ToLower(s.dialect.DriverName()) {
	case "mysql":
		ddl = `CREATE TABLE IF NOT EXISTS _undakit_email_job (
			id VARCHAR(26) PRIMARY KEY, site VARCHAR(140) NOT NULL, actor VARCHAR(190) NOT NULL,
			recipient VARCHAR(254) NOT NULL, subject VARCHAR(255) NOT NULL, body TEXT NOT NULL,
			filename VARCHAR(180) NOT NULL, content_type VARCHAR(120) NOT NULL, data LONGBLOB NOT NULL,
			status VARCHAR(24) NOT NULL, error_code VARCHAR(80) NOT NULL DEFAULT '',
			created_at VARCHAR(30) NOT NULL, updated_at VARCHAR(30) NOT NULL,
			INDEX idx_undakit_email_job_queue (site, status, created_at),
			INDEX idx_undakit_email_job_actor (site, actor, created_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`
	case "postgres":
		ddl = `CREATE TABLE IF NOT EXISTS _undakit_email_job (
			id VARCHAR(26) PRIMARY KEY, site VARCHAR(140) NOT NULL, actor VARCHAR(190) NOT NULL,
			recipient VARCHAR(254) NOT NULL, subject VARCHAR(255) NOT NULL, body TEXT NOT NULL,
			filename VARCHAR(180) NOT NULL, content_type VARCHAR(120) NOT NULL, data BYTEA NOT NULL,
			status VARCHAR(24) NOT NULL, error_code VARCHAR(80) NOT NULL DEFAULT '',
			created_at VARCHAR(30) NOT NULL, updated_at VARCHAR(30) NOT NULL
		)`
	default:
		ddl = `CREATE TABLE IF NOT EXISTS _undakit_email_job (
			id TEXT PRIMARY KEY, site TEXT NOT NULL, actor TEXT NOT NULL, recipient TEXT NOT NULL,
			subject TEXT NOT NULL, body TEXT NOT NULL, filename TEXT NOT NULL, content_type TEXT NOT NULL,
			data BLOB NOT NULL, status TEXT NOT NULL, error_code TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL
		)`
	}
	if _, err := s.db.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("create email job table: %w", err)
	}
	if s.dialect.DriverName() != "mysql" {
		for _, query := range []string{
			`CREATE INDEX IF NOT EXISTS idx_undakit_email_job_queue ON _undakit_email_job (site, status, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_undakit_email_job_actor ON _undakit_email_job (site, actor, created_at)`,
		} {
			if _, err := s.db.ExecContext(ctx, query); err != nil {
				return fmt.Errorf("index email job table: %w", err)
			}
		}
	}
	return nil
}

func (s *Store) Enqueue(ctx context.Context, job Job) error {
	if len(job.Data) == 0 || len(job.Data) > maxAttachmentBytes {
		return fmt.Errorf("email job attachment must be between 1 and %d bytes", maxAttachmentBytes)
	}
	if job.ID == "" {
		job.ID = string(contract.NewEventID())
	}
	if job.Status == "" {
		job.Status = "queued"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, db.Rebind(s.dialect, `INSERT INTO _undakit_email_job
		(id, site, actor, recipient, subject, body, filename, content_type, data, status, error_code, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)`), job.ID, job.Site, job.Actor, job.Recipient, job.Subject, job.Body, job.Filename, job.ContentType, job.Data, job.Status, now, now)
	return err
}

func (s *Store) Get(ctx context.Context, site, actor, id string) (Job, error) {
	var job Job
	var created, updated string
	err := s.db.QueryRowContext(ctx, db.Rebind(s.dialect, `SELECT id, site, actor, recipient, subject, status, error_code, created_at, updated_at
		FROM _undakit_email_job WHERE site = ? AND actor = ? AND id = ?`), site, actor, id).
		Scan(&job.ID, &job.Site, &job.Actor, &job.Recipient, &job.Subject, &job.Status, &job.ErrorCode, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	job.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	job.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return job, nil
}

type Worker struct {
	Store        *Store
	Site         string
	Mailer       *email.Sender
	PollInterval time.Duration
}

func (w *Worker) Run(ctx context.Context) error {
	if w == nil || w.Store == nil || w.Mailer == nil {
		return errors.New("email job worker requires store and mailer")
	}
	interval := w.PollInterval
	if interval <= 0 {
		interval = time.Second
	}
	for {
		processed, err := w.processOne(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Warn("email export worker pass failed; will retry", "site", w.Site, "error", err)
		}
		if processed {
			continue
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (w *Worker) processOne(ctx context.Context) (bool, error) {
	// A stale sending job may have been interrupted by a process restart. Keep
	// live workers untouched and never retry SMTP delivery with an ambiguous
	// outcome, since the provider may already have accepted it.
	cutoff := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	if _, err := w.Store.db.ExecContext(ctx, db.Rebind(w.Store.dialect, `UPDATE _undakit_email_job SET status = 'outcome_unknown', error_code = 'email.delivery_outcome_unknown', updated_at = ? WHERE site = ? AND status = 'sending' AND updated_at < ?`), time.Now().UTC().Format(time.RFC3339Nano), w.Site, cutoff); err != nil {
		return false, err
	}
	var job Job
	var created, updated string
	query := db.Rebind(w.Store.dialect, `SELECT id, site, actor, recipient, subject, body, filename, content_type, data, status, error_code, created_at, updated_at
		FROM _undakit_email_job WHERE site = ? AND status = 'queued' ORDER BY created_at, id LIMIT 1`)
	err := w.Store.db.QueryRowContext(ctx, query, w.Site).Scan(&job.ID, &job.Site, &job.Actor, &job.Recipient, &job.Subject, &job.Body, &job.Filename, &job.ContentType, &job.Data, &job.Status, &job.ErrorCode, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := w.Store.db.ExecContext(ctx, db.Rebind(w.Store.dialect, `UPDATE _undakit_email_job SET status = 'sending', updated_at = ? WHERE site = ? AND id = ? AND status = 'queued'`), now, w.Site, job.ID)
	if err != nil {
		return false, err
	}
	claimed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if claimed != 1 {
		return true, nil
	}
	sendErr := w.Mailer.SendContext(ctx, &email.Message{
		To: []string{job.Recipient}, Subject: job.Subject, TextBody: job.Body,
		Attachments: []email.Attachment{{Filename: job.Filename, ContentType: job.ContentType, Data: job.Data}},
	})
	status, code := "sent", ""
	if sendErr != nil {
		status, code = "outcome_unknown", "email.delivery_outcome_unknown"
	}
	_, updateErr := w.Store.db.ExecContext(context.WithoutCancel(ctx), db.Rebind(w.Store.dialect, `UPDATE _undakit_email_job SET status = ?, error_code = ?, data = ?, updated_at = ? WHERE site = ? AND id = ? AND status = 'sending'`), status, code, []byte{}, time.Now().UTC().Format(time.RFC3339Nano), w.Site, job.ID)
	if updateErr != nil {
		return true, updateErr
	}
	return true, nil
}
