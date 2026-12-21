package emailjobs

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"net"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/senumi-systems/undakit-engine/internal/db"
	"github.com/senumi-systems/undakit-engine/internal/email"
)

func testStore(t *testing.T) (*sql.DB, *Store) {
	t.Helper()
	database, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	store, err := NewStore(database, db.Resolve("libsql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	return database, store
}

func TestEnqueueAndReadJobIsTenantAndActorScoped(t *testing.T) {
	_, store := testStore(t)
	job := Job{ID: "01KORATESTEXPORT000000000001", Site: "site-a", Actor: "user-a", Recipient: "a@example.test", Subject: "Export", Body: "Attached", Filename: "rows.csv", ContentType: "text/csv", Data: []byte("a\nb\n")}
	if err := store.Enqueue(context.Background(), job); err != nil {
		t.Fatal("enqueue:", err)
	}
	got, err := store.Get(context.Background(), "site-a", "user-a", job.ID)
	if err != nil {
		t.Fatal("get:", err)
	}
	if got.Status != "queued" || got.Recipient != job.Recipient {
		t.Fatalf("unexpected job: %+v", got)
	}
	if _, err := store.Get(context.Background(), "site-b", "user-a", job.ID); err != ErrNotFound {
		t.Fatalf("cross-tenant get error = %v", err)
	}
	if _, err := store.Get(context.Background(), "site-a", "user-b", job.ID); err != ErrNotFound {
		t.Fatalf("cross-actor get error = %v", err)
	}
}

func TestWorkerMarksStaleDeliveryUnknownWithoutReplayingIt(t *testing.T) {
	database, store := testStore(t)
	stale := time.Now().UTC().Add(-3 * time.Minute).Format(time.RFC3339Nano)
	_, err := database.Exec(`INSERT INTO _undakit_email_job (id, site, actor, recipient, subject, body, filename, content_type, data, status, error_code, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, "01KORATESTEXPORT000000000002", "site-a", "user-a", "a@example.test", "Export", "Attached", "rows.csv", "text/csv", []byte("a\n"), "sending", "", stale, stale)
	if err != nil {
		t.Fatal(err)
	}
	worker := &Worker{Store: store, Site: "site-a", Mailer: email.NewSender(&email.Config{Host: "unused"})}
	if processed, err := worker.processOne(context.Background()); err != nil || processed {
		t.Fatalf("processOne = %t, %v", processed, err)
	}
	got, err := store.Get(context.Background(), "site-a", "user-a", "01KORATESTEXPORT000000000002")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "outcome_unknown" || got.ErrorCode != "email.delivery_outcome_unknown" {
		t.Fatalf("recovered job = %+v", got)
	}
}

func TestWorkerSendsQueuedJobAndMarksItSent(t *testing.T) {
	_, store := testStore(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = fmt.Fprint(conn, "220 localhost ESMTP\r\n")
		reader := bufio.NewReader(conn)
		for {
			command, readErr := reader.ReadString('\n')
			if readErr != nil {
				break
			}
			switch {
			case len(command) >= 4 && command[:4] == "EHLO":
				_, _ = fmt.Fprint(conn, "250-localhost\r\n250 OK\r\n")
			case len(command) >= 4 && command[:4] == "HELO":
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			case len(command) >= 10 && command[:10] == "MAIL FROM:":
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			case len(command) >= 8 && command[:8] == "RCPT TO:":
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			case len(command) >= 4 && command[:4] == "DATA":
				_, _ = fmt.Fprint(conn, "354 send\r\n")
				for {
					line, _ := reader.ReadString('\n')
					if line == ".\r\n" {
						break
					}
				}
				_, _ = fmt.Fprint(conn, "250 accepted\r\n")
			case len(command) >= 4 && command[:4] == "QUIT":
				_, _ = fmt.Fprint(conn, "221 bye\r\n")
				return
			default:
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			}
		}
	}()
	job := Job{ID: "01KORATESTEXPORT000000000003", Site: "site-a", Actor: "user-a", Recipient: "a@example.test", Subject: "Export", Body: "Attached", Filename: "rows.csv", ContentType: "text/csv", Data: []byte("a\nb\n")}
	if err := store.Enqueue(context.Background(), job); err != nil {
		t.Fatal("enqueue:", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	worker := &Worker{Store: store, Site: "site-a", Mailer: email.NewSender(&email.Config{Host: "127.0.0.1", Port: port, TLSMode: "plain"})}
	processed, err := worker.processOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("processOne = %t, %v", processed, err)
	}
	got, err := store.Get(context.Background(), "site-a", "user-a", job.ID)
	if err != nil || got.Status != "sent" {
		t.Fatalf("job = %+v, err = %v", got, err)
	}
}
