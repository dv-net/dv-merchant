package notify

import (
	"context"
	"testing"

	"github.com/dv-net/dv-merchant/internal/models"
	"github.com/dv-net/dv-merchant/internal/storage"
	"github.com/dv-net/dv-merchant/internal/storage/repos"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_notification_send_history"
	"github.com/dv-net/dv-merchant/internal/storage/repos/repo_notification_send_queue"
	"github.com/dv-net/dv-merchant/internal/storage/storecmn"
	"github.com/dv-net/dv-merchant/pkg/logger"
	mxlogger "github.com/dv-net/mx/logger"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestProcessQueueKeepsExternalFailureUntilRetries(t *testing.T) {
	queue := &memNotifyQueue{rows: []*models.NotificationSendQueue{{
		ID:      uuid.New(),
		Channel: models.EmailDeliveryChannel,
	}}}
	history := &memNotifyHistory{}
	svc := queueService(queue, history, stubSender{result: SendResult{IsExternal: true}})

	svc.processQueue(context.Background())
	require.Empty(t, queue.deleted)
	require.Equal(t, 0, history.creates)

	svc.processQueue(context.Background())
	require.Len(t, queue.deleted, 1)
	require.Equal(t, 0, history.creates)
}

func TestProcessQueueDeletesSuccess(t *testing.T) {
	t.Run("external success", func(t *testing.T) {
		queue := &memNotifyQueue{rows: []*models.NotificationSendQueue{{ID: uuid.New()}}}
		history := &memNotifyHistory{}
		svc := queueService(queue, history, stubSender{result: SendResult{IsExternal: true, IsSuccess: true}})

		svc.processQueue(context.Background())
		require.Len(t, queue.deleted, 1)
		require.Equal(t, 0, history.creates)
	})

	t.Run("smtp success", func(t *testing.T) {
		queue := &memNotifyQueue{rows: []*models.NotificationSendQueue{{ID: uuid.New()}}}
		history := &memNotifyHistory{}
		svc := queueService(queue, history, stubSender{result: SendResult{IsSuccess: true, Sender: "smtp"}})

		svc.processQueue(context.Background())
		require.Len(t, queue.deleted, 1)
		require.Equal(t, 1, history.creates)
	})
}

func queueService(queue *memNotifyQueue, history *memNotifyHistory, sender stubSender) *Service {
	return &Service{
		logger: logger.New("test", mxlogger.Config{Level: "error"}),
		storage: &notifyStorage{
			queue:   queue,
			history: history,
		},
		sender:     sender,
		maxRetries: DefaultMaxRetries,
	}
}

type notifyStorage struct {
	storage.IStorage
	queue   *memNotifyQueue
	history *memNotifyHistory
}

func (s *notifyStorage) NotificationSendQueue(...repos.Option) repo_notification_send_queue.Querier {
	return s.queue
}

func (s *notifyStorage) NotificationSendHistory(...repos.Option) repo_notification_send_history.ICustomQuerier {
	return s.history
}

type stubSender struct {
	result SendResult
}

func (s stubSender) Send(context.Context, models.NotificationSendQueue) SendResult {
	return s.result
}

type memNotifyQueue struct {
	rows     []*models.NotificationSendQueue
	deleted  map[uuid.UUID]struct{}
	attempts map[uuid.UUID]int32
}

func (q *memNotifyQueue) Create(context.Context, repo_notification_send_queue.CreateParams) (*models.NotificationSendQueue, error) {
	return &models.NotificationSendQueue{}, nil
}

func (q *memNotifyQueue) Delete(_ context.Context, id uuid.UUID) error {
	if q.deleted == nil {
		q.deleted = map[uuid.UUID]struct{}{}
	}
	q.deleted[id] = struct{}{}
	return nil
}

func (q *memNotifyQueue) GetById(context.Context, uuid.UUID) (*models.NotificationSendQueue, error) {
	return &models.NotificationSendQueue{}, nil
}

func (q *memNotifyQueue) GetQueuedNotifications(context.Context, int32) ([]*models.NotificationSendQueue, error) {
	out := make([]*models.NotificationSendQueue, 0, len(q.rows))
	for _, row := range q.rows {
		if _, gone := q.deleted[row.ID]; gone {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

func (q *memNotifyQueue) IncreaseAttempts(_ context.Context, id uuid.UUID) (int32, error) {
	if q.attempts == nil {
		q.attempts = map[uuid.UUID]int32{}
	}
	q.attempts[id]++
	return q.attempts[id], nil
}

type memNotifyHistory struct {
	creates int
}

func (h *memNotifyHistory) Create(context.Context, repo_notification_send_history.CreateParams) error {
	h.creates++
	return nil
}

func (h *memNotifyHistory) ExistWasSentRecently(context.Context, repo_notification_send_history.ExistWasSentRecentlyParams) (bool, error) {
	return false, nil
}

func (h *memNotifyHistory) GetById(context.Context, uuid.UUID) (*models.NotificationSendHistory, error) {
	return &models.NotificationSendHistory{}, nil
}

func (h *memNotifyHistory) GetPendingNotifications(context.Context) ([]*models.NotificationSendHistory, error) {
	return nil, nil
}

func (h *memNotifyHistory) Update(context.Context, repo_notification_send_history.UpdateParams) (*models.NotificationSendHistory, error) {
	return &models.NotificationSendHistory{}, nil
}

func (h *memNotifyHistory) DeleteOldHistory(context.Context) (int64, error) { return 0, nil }

func (h *memNotifyHistory) GetHistoryByUser(context.Context, uuid.UUID, repo_notification_send_history.GetHistoryByUserParams) (*storecmn.FindResponseWithFullPagination[*models.NotificationSendHistory], error) {
	return &storecmn.FindResponseWithFullPagination[*models.NotificationSendHistory]{}, nil
}

var (
	_ repo_notification_send_queue.Querier          = (*memNotifyQueue)(nil)
	_ repo_notification_send_history.ICustomQuerier = (*memNotifyHistory)(nil)
)
