package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"ovd/internal/domain"
)

// Init rejects invalid arguments before touching initOnce, so these
// cases are safe to run in any order and never open a real connection.
func TestInitValidation(t *testing.T) {
	if _, err := Init(nil, "postgres://localhost/db"); err == nil {
		t.Error("Init(nil ctx) returned nil error, want non-nil")
	}
	if _, err := Init(context.Background(), ""); err == nil {
		t.Error("Init(empty DATABASE_URL) returned nil error, want non-nil")
	}
	if _, err := Init(context.Background(), "   "); err == nil {
		t.Error("Init(whitespace DATABASE_URL) returned nil error, want non-nil")
	}
}

func TestPingNilDB(t *testing.T) {
	if err := Ping(context.Background(), nil); err == nil {
		t.Fatal("Ping with nil db returned nil error, want non-nil")
	}
}

func TestDecodeRecentLead(t *testing.T) {
	createdAt := time.Date(2026, time.November, 17, 10, 0, 0, 0, time.UTC)
	lead, err := decodeRecentLead(
		"signal-id",
		"freelance",
		"telegram",
		8,
		[]byte(`["Go","PostgreSQL"]`),
		[]byte(`{"signal":{"text":"Build an API"},"qualification":{"is_relevant":true},"qualified_at":"2026-11-17T09:00:00Z"}`),
		sql.NullTime{Time: createdAt, Valid: true},
		"contacted",
	)
	if err != nil {
		t.Fatalf("decodeRecentLead: %v", err)
	}

	if lead.Signal.ID != "signal-id" || lead.Signal.Source != "telegram" ||
		lead.JobType != "freelance" || lead.Qualification.Score != 8 {
		t.Errorf("decoded lead metadata = %+v", lead)
	}
	if len(lead.Qualification.TechStack) != 2 ||
		lead.Qualification.TechStack[0] != "Go" ||
		lead.Qualification.TechStack[1] != "PostgreSQL" {
		t.Errorf("decoded tech stack = %v", lead.Qualification.TechStack)
	}
	if want := time.Date(2026, time.November, 17, 9, 0, 0, 0, time.UTC); !lead.QualifiedAt.Equal(want) {
		t.Errorf("QualifiedAt = %s, want %s", lead.QualifiedAt, want)
	}
	if lead.Status != "contacted" {
		t.Errorf("Status = %q, want contacted", lead.Status)
	}
}

func TestDecodeRecentLeadFallsBackToCreatedAt(t *testing.T) {
	createdAt := time.Date(2026, time.November, 17, 10, 0, 0, 0, time.UTC)
	lead, err := decodeRecentLead(
		"signal-id",
		"vacancy",
		"habr",
		7,
		nil,
		[]byte(`{}`),
		sql.NullTime{Time: createdAt, Valid: true},
		"",
	)
	if err != nil {
		t.Fatalf("decodeRecentLead: %v", err)
	}
	if !lead.QualifiedAt.Equal(createdAt) {
		t.Errorf("QualifiedAt = %s, want %s", lead.QualifiedAt, createdAt)
	}
	if lead.Qualification.TechStack == nil {
		t.Error("TechStack is nil, want an empty slice")
	}
	if lead.Status != "new" {
		t.Errorf("Status = %q, want new", lead.Status)
	}
}

func newSQLMockDB(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, mock
}

func TestSaveLeadValidatesArgs(t *testing.T) {
	lead := domain.QualifiedLead{
		Signal:        domain.RawSignal{ID: "s1", Source: "hh", JobType: "vacancy"},
		Qualification: domain.Qualification{Score: 7},
		JobType:       "vacancy",
	}
	if err := SaveLead(nil, nil, lead); err == nil {
		t.Error("SaveLead(nil ctx) succeeded, want error")
	}
	db, _ := newSQLMockDB(t)
	if err := SaveLead(context.Background(), nil, lead); err == nil {
		t.Error("SaveLead(nil db) succeeded, want error")
	}
	if err := SaveLead(context.Background(), db, lead); err == nil {
		t.Error("SaveLead with unmocked exec succeeded, want error")
	}
}

func TestSaveLeadNormalizesInvalidStatus(t *testing.T) {
	db, mock := newSQLMockDB(t)
	lead := domain.QualifiedLead{
		Signal:        domain.RawSignal{ID: "11111111-1111-1111-1111-111111111111", Source: "hh", JobType: "vacancy"},
		Qualification: domain.Qualification{Score: 7, TechStack: []string{"Go"}},
		JobType:       "vacancy",
		Status:        "bogus-status",
	}

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO highway_leads`)).
		WithArgs(lead.Signal.ID, "vacancy", "hh", 7, sqlmock.AnyArg(), sqlmock.AnyArg(), "new").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := SaveLead(context.Background(), db, lead); err != nil {
		t.Fatalf("SaveLead: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestSaveLeadKeepsValidStatus(t *testing.T) {
	db, mock := newSQLMockDB(t)
	lead := domain.QualifiedLead{
		Signal:        domain.RawSignal{ID: "22222222-2222-2222-2222-222222222222", Source: "reddit", JobType: "freelance"},
		Qualification: domain.Qualification{Score: 9},
		JobType:       "freelance",
		Status:        "contacted",
	}

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO highway_leads`)).
		WithArgs(lead.Signal.ID, "freelance", "reddit", 9, sqlmock.AnyArg(), sqlmock.AnyArg(), "contacted").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := SaveLead(context.Background(), db, lead); err != nil {
		t.Fatalf("SaveLead: %v", err)
	}
}

func TestSaveLeadExecError(t *testing.T) {
	db, mock := newSQLMockDB(t)
	lead := domain.QualifiedLead{
		Signal:        domain.RawSignal{ID: "33333333-3333-3333-3333-333333333333", Source: "hh", JobType: "vacancy"},
		Qualification: domain.Qualification{Score: 5},
		JobType:       "vacancy",
	}

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO highway_leads`)).
		WillReturnError(errors.New("connection reset"))

	if err := SaveLead(context.Background(), db, lead); err == nil {
		t.Fatal("SaveLead succeeded on exec error")
	}
}

func TestPingValidation(t *testing.T) {
	db, mock := newSQLMockDB(t)
	if err := Ping(nil, db); err == nil {
		t.Error("Ping(nil ctx) succeeded, want error")
	}
	if err := Ping(context.Background(), nil); err == nil {
		t.Error("Ping(nil db) succeeded, want error")
	}

	pingDB, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer pingDB.Close()

	mock.ExpectPing().WillReturnError(nil)
	if err := Ping(context.Background(), pingDB); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	closedDB, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	_ = closedDB.Close()
	if err := Ping(context.Background(), closedDB); err == nil {
		t.Error("Ping on closed db succeeded, want error")
	}
}

func TestGetRecentLeadsNotInitialized(t *testing.T) {
	old := db
	db = nil
	defer func() { db = old }()

	if _, err := GetRecentLeads(context.Background(), 10); err == nil {
		t.Fatal("GetRecentLeads with nil db succeeded, want error")
	}
}

func withPackageDB(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	old := db
	db = sqlDB
	t.Cleanup(func() { db = old })
}

func TestGetRecentLeadsEmpty(t *testing.T) {
	sqlDB, mock := newSQLMockDB(t)
	withPackageDB(t, sqlDB)

	mock.ExpectQuery(regexp.QuoteMeta(`FROM highway_leads`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{"id", "track", "source", "score", "tech_stack", "payload", "created_at", "status"}))

	leads, err := GetRecentLeads(context.Background(), 25)
	if err != nil {
		t.Fatalf("GetRecentLeads: %v", err)
	}
	if leads == nil || len(leads) != 0 {
		t.Fatalf("leads = %#v, want empty non-nil slice", leads)
	}
}

func TestGetRecentLeadsRows(t *testing.T) {
	sqlDB, mock := newSQLMockDB(t)
	withPackageDB(t, sqlDB)

	createdAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	mock.ExpectQuery(regexp.QuoteMeta(`FROM highway_leads`)).
		WithArgs(10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "track", "source", "score", "tech_stack", "payload", "created_at", "status"}).
			AddRow("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", "freelance", "hh", 8,
				[]byte(`["Go"]`),
				[]byte(`{"signal":{"text":"hi"},"qualification":{"is_relevant":true},"qualified_at":"2026-12-01T10:00:00Z"}`),
				createdAt, "new").
			AddRow("bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", "vacancy", "reddit", 6,
				nil,
				[]byte(`{}`),
				nil, "legacy-status"))

	leads, err := GetRecentLeads(context.Background(), 10)
	if err != nil {
		t.Fatalf("GetRecentLeads: %v", err)
	}
	if len(leads) != 2 {
		t.Fatalf("len(leads) = %d, want 2", len(leads))
	}
	if leads[0].Signal.ID != "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa" || leads[0].JobType != "freelance" {
		t.Fatalf("lead[0] = %+v", leads[0])
	}
	// Invalid stored status falls back to "new".
	if leads[1].Status != domain.LeadStatusNew {
		t.Fatalf("lead[1].Status = %q, want %q", leads[1].Status, domain.LeadStatusNew)
	}
}

func TestGetRecentLeadsQueryError(t *testing.T) {
	sqlDB, mock := newSQLMockDB(t)
	withPackageDB(t, sqlDB)

	mock.ExpectQuery(regexp.QuoteMeta(`FROM highway_leads`)).
		WillReturnError(errors.New("syntax error"))

	if _, err := GetRecentLeads(context.Background(), 10); err == nil {
		t.Fatal("GetRecentLeads succeeded on query error")
	}
}

func TestGetRecentLeadsBadPayload(t *testing.T) {
	sqlDB, mock := newSQLMockDB(t)
	withPackageDB(t, sqlDB)

	mock.ExpectQuery(regexp.QuoteMeta(`FROM highway_leads`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "track", "source", "score", "tech_stack", "payload", "created_at", "status"}).
			AddRow("cccccccc-cccc-cccc-cccc-cccccccccccc", "freelance", "hh", 8,
				[]byte(`["Go"]`), []byte(`{corrupt`), nil, "new"))

	if _, err := GetRecentLeads(context.Background(), 10); err == nil {
		t.Fatal("GetRecentLeads decoded corrupt payload, want error")
	}
}

func TestGetRecentLeadsBadTechStack(t *testing.T) {
	sqlDB, mock := newSQLMockDB(t)
	withPackageDB(t, sqlDB)

	mock.ExpectQuery(regexp.QuoteMeta(`FROM highway_leads`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "track", "source", "score", "tech_stack", "payload", "created_at", "status"}).
			AddRow("dddddddd-dddd-dddd-dddd-dddddddddddd", "freelance", "hh", 8,
				[]byte(`"not-an-array"`), []byte(`{}`), nil, "new"))

	if _, err := GetRecentLeads(context.Background(), 10); err == nil {
		t.Fatal("GetRecentLeads decoded corrupt tech_stack, want error")
	}
}

func TestDecodeRecentLeadBadJSON(t *testing.T) {
	if _, err := decodeRecentLead("id", "freelance", "hh", 1, nil, []byte(`{bad`), sql.NullTime{}, "new"); err == nil {
		t.Error("decodeRecentLead accepted corrupt payload")
	}
	if _, err := decodeRecentLead("id", "freelance", "hh", 1, []byte(`{bad`), []byte(`{}`), sql.NullTime{}, "new"); err == nil {
		t.Error("decodeRecentLead accepted corrupt tech_stack")
	}
}
