package asrclient

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "mynah/gen/go/proto/asr/v1"
)

func TestDialAndClose(t *testing.T) {
	c, err := Dial("passthrough:///worker")
	if err != nil {
		t.Fatal(err)
	}
	if c == nil || c.conn == nil || c.ASR == nil {
		t.Fatal("Dial returned an incomplete client")
	}
	if got := c.conn.GetState(); got != connectivity.Idle {
		t.Errorf("state after Dial = %v, want IDLE", got)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if got := c.conn.GetState(); got != connectivity.Shutdown {
		t.Errorf("state after Close = %v, want SHUTDOWN", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := c.ASR.Health(ctx, &pb.HealthRequest{}); status.Code(err) != codes.Canceled {
		t.Fatalf("Health after Close = %v, want Canceled", err)
	}
}

type testASR struct {
	pb.UnimplementedAsrEngineServer
	health  func(context.Context) (*pb.HealthReply, error)
	session func(pb.AsrEngine_SessionServer) error
}

func (s *testASR) Health(ctx context.Context, _ *pb.HealthRequest) (*pb.HealthReply, error) {
	return s.health(ctx)
}

func (s *testASR) Session(stream pb.AsrEngine_SessionServer) error {
	return s.session(stream)
}

func dialTestServer(t *testing.T, srv pb.AsrEngineServer) *Client {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.WaitForHandlers(true))
	pb.RegisterAsrEngineServer(server, srv)
	go server.Serve(lis)
	t.Cleanup(server.Stop)
	c, err := Dial(lis.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestHealth(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply *pb.HealthReply
		err   error
	}{
		{"ready", &pb.HealthReply{Ready: true, Detail: "online"}, nil},
		{"loading", &pb.HealthReply{Detail: "loading model"}, nil},
		{"error", nil, status.Error(codes.Unavailable, "worker offline")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := dialTestServer(t, &testASR{health: func(context.Context) (*pb.HealthReply, error) {
				return tc.reply, tc.err
			}})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			got, err := c.ASR.Health(ctx, &pb.HealthRequest{})
			if !errors.Is(err, tc.err) || !proto.Equal(got, tc.reply) {
				t.Fatalf("Health = (%v, %v), want (%v, %v)", got, err, tc.reply, tc.err)
			}
		})
	}
}

func TestHealthCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c := dialTestServer(t, &testASR{health: func(serverCtx context.Context) (*pb.HealthReply, error) {
		// Cancel the client only once the RPC has reached the server.
		cancel()
		<-serverCtx.Done()
		return nil, serverCtx.Err()
	}})
	if _, err := c.ASR.Health(ctx, &pb.HealthRequest{}); status.Code(err) != codes.Canceled {
		t.Fatalf("Health = %v, want Canceled", err)
	}
}

func TestSession(t *testing.T) {
	frames := []*pb.ClientFrame{
		{Msg: &pb.ClientFrame_Start{Start: &pb.SessionSpec{SessionId: "mic", Codec: "opus"}}},
		{Msg: &pb.ClientFrame_Audio{Audio: &pb.AudioPacket{Data: []byte{0xf8, 0xff, 0xfe}, Seq: 7}}},
	}
	transcript := &pb.Transcript{Text: "hello", Final: true, Utterance: 1}
	c := dialTestServer(t, &testASR{session: func(stream pb.AsrEngine_SessionServer) error {
		for _, want := range frames {
			got, err := stream.Recv()
			if err != nil {
				return err
			}
			if !proto.Equal(got, want) {
				return status.Errorf(codes.InvalidArgument, "received %v, want %v", got, want)
			}
		}
		return stream.Send(&pb.ServerFrame{Msg: &pb.ServerFrame_Transcript{Transcript: transcript}})
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := c.ASR.Session(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range frames {
		if err := stream.Send(frame); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	got, err := stream.Recv()
	if err != nil || !proto.Equal(got.GetTranscript(), transcript) {
		t.Fatalf("Recv = (%v, %v), want %v", got, err, transcript)
	}
	if _, err := stream.Recv(); err != io.EOF {
		t.Fatalf("final Recv = %v, want EOF", err)
	}
}
