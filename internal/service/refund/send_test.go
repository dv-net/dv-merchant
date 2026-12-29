package refund

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"

	"github.com/dv-net/dv-merchant/internal/service/processing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
)

func TestIsAmbiguousProcessingError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"error before the call", errors.New("fetch blocked transaction: no rows"), false},
		{"business error of processing", connect.NewError(connect.CodeInternal, errors.New("refund already exists")), false},
		{"invalid argument", connect.NewError(connect.CodeInvalidArgument, errors.New("invalid totp")), false},
		{"processing unavailable", connect.NewError(connect.CodeUnavailable, errors.New("connection refused")), true},
		{"deadline exceeded", connect.NewError(connect.CodeDeadlineExceeded, errors.New("timeout")), true},
		{"unknown", connect.NewError(connect.CodeUnknown, errors.New("eof")), true},
		{"wrapped context deadline", fmt.Errorf("create refund in processing: %w", context.DeadlineExceeded), true},
		{"wrapped unavailable", fmt.Errorf("send: %w", connect.NewError(connect.CodeUnavailable, errors.New("x"))), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isAmbiguousProcessingError(tt.err))
		})
	}
}

func TestUnsentLastError(t *testing.T) {
	totp := "123456"
	needsTOTP := convertProcessingError(rpcError(processing.RPCCodeTwoFactorRequired))

	assert.False(t, unsentLastError(needsTOTP, nil).Valid, "waiting for the approval is not an error")
	assert.True(t, unsentLastError(needsTOTP, &totp).Valid)

	other := unsentLastError(convertProcessingError(rpcError(processing.RPCCodeRefundSourceInvalid)), nil)
	assert.True(t, other.Valid)
	assert.Contains(t, other.String, ErrRefundSourceInvalid.Error())
}

// rpcError is an error of processing with the rpc code in the metadata
func rpcError(code int) error {
	err := connect.NewError(connect.CodeInternal, errors.New("processing error"))
	err.Meta().Set("rpc-code", strconv.Itoa(code))

	return fmt.Errorf("create refund in processing: %w", err)
}
