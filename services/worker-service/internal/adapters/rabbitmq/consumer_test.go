package rabbitmqadapter

import (
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
)

func TestParseRetryAttempt_AllNumericTypes(t *testing.T) {
	tests := []struct {
		name string
		val  any
		want int
	}{
		{name: "nil table", val: nil, want: 0},
		{name: "int", val: int(2), want: 2},
		{name: "int8", val: int8(1), want: 1},
		{name: "int16", val: int16(3), want: 3},
		{name: "int32", val: int32(2), want: 2},
		{name: "int64", val: int64(4), want: 4},
		{name: "uint", val: uint(1), want: 1},
		{name: "uint8", val: uint8(2), want: 2},
		{name: "uint16", val: uint16(3), want: 3},
		{name: "uint32", val: uint32(2), want: 2},
		{name: "uint64", val: uint64(3), want: 3},
		{name: "float64", val: float64(2), want: 2},
		{name: "unexpected string", val: "2", want: 0},
	}

	if got := parseRetryAttempt(nil); got != 0 {
		t.Fatalf("nil headers = %d, want 0", got)
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseRetryAttempt(amqp.Table{retryAttemptHeader: tc.val})
			if got != tc.want {
				t.Fatalf("parseRetryAttempt(%T(%v)) = %d, want %d", tc.val, tc.val, got, tc.want)
			}
		})
	}
}
