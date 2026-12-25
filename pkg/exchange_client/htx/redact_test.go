package htx

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dv-net/dv-merchant/pkg/logger"
)

type captureLogger struct {
	logger.Logger
	out strings.Builder
}

func (l *captureLogger) Debugln(args ...any) { fmt.Fprintln(&l.out, args...) }
func (l *captureLogger) Errorln(args ...any) { fmt.Fprintln(&l.out, args...) }

func TestAccessKeyIsNotLogged(t *testing.T) {
	const accessKey = "test-access-key"
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.URL.Query().Get("access-key")
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	defer srv.Close()
	baseURL, err := url.Parse(srv.URL)
	require.NoError(t, err)

	log := &captureLogger{}
	c := NewClient(&ClientOptions{AccessKey: accessKey, SecretKey: "secret", BaseURL: baseURL}, nil, WithLogger(log))
	do := func() error {
		var dest map[string]any
		return c.DoPlain(context.Background(), http.MethodGet, "/v2/user/api-key", true, &dest, map[string]string{"access-key": accessKey})
	}

	require.NoError(t, do())
	require.Equal(t, accessKey, gotKey, "the request itself must carry the real key")

	srv.Close()
	err = do()
	require.Error(t, err)
	require.NotContains(t, err.Error(), accessKey)
	require.NotContains(t, err.Error(), "Signature=")

	require.Contains(t, log.out.String(), "access-key=***REDACTED***")
	require.NotContains(t, log.out.String(), accessKey)
}
