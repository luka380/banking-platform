package shared

import (
	"context"
	"log"
	"regexp"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"
)

// DialGRPC creates a gRPC client connection with retry and keepalive settings
// suitable for Kubernetes where services may start in any order.
//
// The connection is lazy — it won't block or fail if the target is not yet
// available. gRPC keeps connecting in the background, and repeatReads bridges the time.
//
// Extra grpc.DialOption values may be passed; they are appended after the
// built-in defaults. Callers wire grpcmw.UnaryClientSagaContextInterceptor
// here so saga_id/step metadata propagates onto outgoing RPCs. The
// interceptor itself lives in contract/shared/grpcmw, which would create
// a package import cycle if referenced from this file (grpcmw → saga →
// shared) — so the wiring is done at the call site.
func DialGRPC(addr string, extra ...grpc.DialOption) (*grpc.ClientConn, error) {
	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithChainUnaryInterceptor(repeatReads),
		grpc.WithConnectParams(grpc.ConnectParams{
			Backoff: backoff.Config{
				BaseDelay:  500 * time.Millisecond,
				Multiplier: 2.0,
				MaxDelay:   10 * time.Second,
			},
			MinConnectTimeout: 5 * time.Second,
		}),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                30 * time.Second,
			Timeout:             10 * time.Second,
			PermitWithoutStream: true,
		}),
	}
	opts = append(opts, extra...)
	// The name is looked up at every connection attempt. The resolver of gRPC would wait up
	// to two minutes before it looks again for a service that was away.
	return grpc.NewClient("passthrough:///"+addr, opts...)
}

// DialService connects a service to another one. A service that was away is used again as
// soon as it is back, and a call waits at most two seconds for that. No call is repeated:
// the caller knows what to do about an unknown result.
func DialService(addr string, extra ...grpc.DialOption) (*grpc.ClientConn, error) {
	const limit = 2 * time.Second
	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithConnectParams(grpc.ConnectParams{
			Backoff:           backoff.Config{BaseDelay: 200 * time.Millisecond, Multiplier: 1.6, Jitter: 0.2, MaxDelay: limit},
			MinConnectTimeout: limit,
		}),
		grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			waitForConnection(ctx, conn, limit)
			return invoke(ctx, method, req, reply, conn, opts...)
		}),
	}
	return grpc.NewClient("passthrough:///"+addr, append(opts, extra...)...)
}

// MustDialGRPC is like DialGRPC but logs and continues on error
// (the connection will retry in the background). Extra DialOption values
// are forwarded to DialGRPC.
func MustDialGRPC(addr string, extra ...grpc.DialOption) *grpc.ClientConn {
	conn, err := DialGRPC(addr, extra...)
	if err != nil {
		log.Printf("warn: initial gRPC dial to %s failed: %v (will retry)", addr, err)
	}
	return conn
}

const (
	readAttempts = 5
	readyWithin  = 8 * time.Second
)

var readMethod = regexp.MustCompile(`/(Get|List|Check|Validate|Calculate|Convert|Lookup|Resolve)[A-Za-z]*$`)

// repeatReads sends a read again when the service does not answer. Anything else is sent
// once: when the connection breaks, the service may have done it already, and a repeated
// order or payment would be a second one. Such a call waits for a connection first.
func repeatReads(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if !readMethod.MatchString(method) {
		waitForConnection(ctx, conn, readyWithin)
		return invoke(ctx, method, req, reply, conn, opts...)
	}
	for attempt, pause := 1, 500*time.Millisecond; ; attempt, pause = attempt+1, 2*pause {
		err := invoke(ctx, method, req, reply, conn, opts...)
		if code := status.Code(err); (code != codes.Unavailable && code != codes.DeadlineExceeded) || attempt == readAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(pause):
		}
	}
}

func waitForConnection(ctx context.Context, conn *grpc.ClientConn, limit time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if conn.GetState() == connectivity.TransientFailure {
		conn.ResetConnectBackoff() // do not sit out the pause between two attempts
	}
	for {
		state := conn.GetState()
		if state == connectivity.Ready || state == connectivity.Shutdown {
			return
		}
		conn.Connect()
		if !conn.WaitForStateChange(ctx, state) {
			return
		}
	}
}
