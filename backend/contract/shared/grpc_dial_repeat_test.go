package shared

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

func serve(t *testing.T, addr string, handler grpc.StreamHandler) string {
	t.Helper()
	listener, err := net.Listen("tcp", addr)
	require.NoError(t, err)
	server := grpc.NewServer(grpc.UnknownServiceHandler(handler))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return listener.Addr().String()
}

// A service takes an order and dies before it answers. The order is not sent again.
func TestDialGRPC_RepeatsOnlyReads(t *testing.T) {
	var calls atomic.Int32
	addr := serve(t, "127.0.0.1:0", func(any, grpc.ServerStream) error {
		calls.Add(1)
		return status.Error(codes.Unavailable, "the connection is lost")
	})
	conn, err := DialGRPC(addr)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	for method, want := range map[string]int32{"CreateOrder": 1, "InvestInFund": 1, "ExecutePayment": 1, "GetOrder": readAttempts} {
		calls.Store(0)
		err := conn.Invoke(context.Background(), "/bank.Service/"+method, &emptypb.Empty{}, &emptypb.Empty{})
		require.Equal(t, codes.Unavailable, status.Code(err))
		require.Equal(t, want, calls.Load(), method)
	}
}

// A service that is just starting gets the order as soon as it is there.
func TestDialGRPC_WaitsForAService(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	conn, err := DialGRPC(addr)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	// The resolver "dns" pauses up to two minutes after a name was not found.
	require.Equal(t, "passthrough:///"+addr, conn.Target())

	var calls atomic.Int32
	done := make(chan error, 1)
	go func() {
		done <- conn.Invoke(context.Background(), "/bank.Service/CreateOrder", &emptypb.Empty{}, &emptypb.Empty{})
	}()
	time.Sleep(700 * time.Millisecond)
	serve(t, addr, func(_ any, stream grpc.ServerStream) error {
		calls.Add(1)
		return stream.SendMsg(&emptypb.Empty{})
	})
	require.NoError(t, <-done)
	require.EqualValues(t, 1, calls.Load())
}

// The other service is away for a while. The first call after it is back works, although
// the last attempts to connect have failed. While it is away, a call fails soon.
func TestDialService_UsesAServiceThatIsBack(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	conn, err := DialService(addr)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	call := func() error {
		return conn.Invoke(context.Background(), "/bank.Service/UpdateBalance", &emptypb.Empty{}, &emptypb.Empty{})
	}
	began := time.Now()
	require.Equal(t, codes.Unavailable, status.Code(call()))
	require.Less(t, time.Since(began), 4*time.Second)
	var calls atomic.Int32
	serve(t, addr, func(_ any, stream grpc.ServerStream) error {
		if calls.Add(1) == 2 {
			return status.Error(codes.Unavailable, "the connection is lost")
		}
		return stream.SendMsg(&emptypb.Empty{})
	})
	require.NoError(t, call())
	require.Equal(t, codes.Unavailable, status.Code(call()), "a lost answer is reported")
	require.EqualValues(t, 2, calls.Load(), "and not repeated")
}
