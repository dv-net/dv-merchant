package admin_gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	admin_requests "github.com/dv-net/dv-merchant/pkg/admin_gateway/requests"
)

const (
	MethodHeartBeat = "/system/heartbeat"
)

type ISystem interface {
	HeartBeat(ctx context.Context, analyticsData *admin_requests.AnalyticsData) error
}

var _ ISystem = (*Service)(nil)

func (s *Service) HeartBeat(ctx context.Context, analyticsData *admin_requests.AnalyticsData) error {
	data := admin_requests.HeartBeatRequest{
		TS: time.Now(),
	}
	if analyticsData != nil {
		data.AnalyticsData = analyticsData
	}
	buf, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal heart beat request: %w", err)
	}

	_, err = s.sendRequest(ctx, MethodHeartBeat, http.MethodPost, buf, nil)
	return err
}
