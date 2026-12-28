package onramp

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"ovd/internal/domain"
)

// MockSource emits canned RawSignals tagged with JobType for local
// pipeline testing. Enable with MOCK_ONRAMP=1.
type MockSource struct {
	log      *slog.Logger
	interval time.Duration
	now      func() time.Time
}

func NewMockSource(log *slog.Logger) *MockSource {
	return newMockSource(log, 20*time.Second, time.Now)
}

func newMockSource(log *slog.Logger, interval time.Duration, now func() time.Time) *MockSource {
	if now == nil {
		now = time.Now
	}
	return &MockSource{
		log:      log.With("component", "mock_onramp"),
		interval: interval,
		now:      now,
	}
}

func (m *MockSource) Name() string {
	return "mock"
}

func (m *MockSource) Start(ctx context.Context, out chan<- domain.RawSignal) error {
	m.log.Info("mock onramp started")

	// A pre-cancelled context must not emit: the select below would
	// randomly choose the out case when both are ready.
	if ctx.Err() != nil {
		return nil
	}

	receivedAt := m.now().UTC()
	signals := []domain.RawSignal{
		{
			ID:         uuid.NewString(),
			Source:     "mock_freelance",
			URL:        "https://example.com/gigs/1",
			Text:       "Нужен Senior Go-разработчик на проект: миграция пайплайна обработки заказов на Go + PostgreSQL, дедупликация, REST API для CRM. Удаленно, проектная занятость 2-3 месяца.",
			ReceivedAt: receivedAt,
			JobType:    "freelance",
		},
		{
			ID:         uuid.NewString(),
			Source:     "mock_vacancy",
			URL:        "https://example.com/jobs/2",
			Text:       "Вакансия: Middle/Senior Go Developer, полная занятость, удаленно. Стек: Go, PostgreSQL, Docker. Гибкий график, оформление по ТК.",
			ReceivedAt: receivedAt,
			JobType:    "vacancy",
		},
		{
			ID:         uuid.NewString(),
			Source:     "mock_freelance",
			URL:        "https://example.com/gigs/3",
			Text:       "Сделать парсер Telegram-каналов на Go с MTProto, фильтрацией спама и выгрузкой в Google Sheets. Разовый проект, бюджет обсуждается.",
			ReceivedAt: receivedAt,
			JobType:    "freelance",
		},
	}

	for i, sig := range signals {
		if i > 0 {
			timer := time.NewTimer(m.interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
		}

		select {
		case out <- sig:
			m.log.Info("mock signal emitted", "id", sig.ID, "job_type", sig.JobType)
		case <-ctx.Done():
			return nil
		}
	}

	m.log.Info("mock signals exhausted, idling")
	<-ctx.Done()
	return nil
}
