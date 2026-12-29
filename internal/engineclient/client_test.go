package engineclient

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/status"

	pb "mynah/gen/go/proto/avatarengine/v1"
)

func TestDialAndClose(t *testing.T) {
	c, err := Dial("passthrough:///worker")
	if err != nil {
		t.Fatal(err)
	}
	if c == nil || c.conn == nil || c.AE == nil {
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
	if _, err := c.AE.Health(ctx, &pb.HealthRequest{}); status.Code(err) != codes.Canceled {
		t.Fatalf("Health after Close = %v, want Canceled", err)
	}
}

type fakeEngine struct {
	pb.UnimplementedAvatarEngineServer
	healthErr  error
	videoBytes int
}

func (s *fakeEngine) Health(context.Context, *pb.HealthRequest) (*pb.HealthReply, error) {
	if s.healthErr != nil {
		return nil, s.healthErr
	}
	return &pb.HealthReply{Ready: true, Detail: "warm"}, nil
}

func (s *fakeEngine) Preload(_ context.Context, req *pb.PreloadRequest) (*pb.PreloadReply, error) {
	return &pb.PreloadReply{Ready: true, Already: true, Detail: "cached " + req.Avatar}, nil
}

func (s *fakeEngine) Session(stream pb.AvatarEngine_SessionServer) error {
	frame, err := stream.Recv()
	if err != nil {
		return err
	}
	if frame.GetStart().GetSessionId() != "session-1" {
		return status.Error(codes.InvalidArgument, "expected session-1 start")
	}
	ready := &pb.Ready{Fps: 25}
	if err := stream.Send(&pb.ServerFrame{Msg: &pb.ServerFrame_Ready{Ready: ready}}); err != nil {
		return err
	}
	video := &pb.VideoFrame{Data: make([]byte, s.videoBytes)}
	return stream.Send(&pb.ServerFrame{Msg: &pb.ServerFrame_Video{Video: video}})
}

func dialTestServer(t *testing.T, srv pb.AvatarEngineServer) *Client {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// Let the client enforce its 16 MiB receive limit on large video frames.
	server := grpc.NewServer(grpc.WaitForHandlers(true), grpc.MaxSendMsgSize(32<<20))
	pb.RegisterAvatarEngineServer(server, srv)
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
	c := dialTestServer(t, &fakeEngine{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	reply, err := c.AE.Health(ctx, &pb.HealthRequest{})
	if err != nil || !reply.GetReady() || reply.GetDetail() != "warm" {
		t.Fatalf("Health = (%v, %v), want ready and warm", reply, err)
	}
}

func TestHealthUnavailable(t *testing.T) {
	c := dialTestServer(t, &fakeEngine{healthErr: status.Error(codes.Unavailable, "warming up")})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := c.AE.Health(ctx, &pb.HealthRequest{})
	if status.Code(err) != codes.Unavailable || status.Convert(err).Message() != "warming up" {
		t.Fatalf("Health = %v, want Unavailable with worker detail", err)
	}
}

func TestPreload(t *testing.T) {
	c := dialTestServer(t, &fakeEngine{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	reply, err := c.AE.Preload(ctx, &pb.PreloadRequest{Avatar: "avatar-1"})
	if err != nil || !reply.GetReady() || !reply.GetAlready() || reply.GetDetail() != "cached avatar-1" {
		t.Fatalf("Preload = (%v, %v), want ready and cached avatar-1", reply, err)
	}
}

func TestSession(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		code codes.Code
	}{
		{"small frame", 1024, codes.OK},
		{"above gRPC default", 5 << 20, codes.OK},
		{"above client limit", 17 << 20, codes.ResourceExhausted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := dialTestServer(t, &fakeEngine{videoBytes: tc.size})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			stream, err := c.AE.Session(ctx)
			if err != nil {
				t.Fatal(err)
			}
			spec := &pb.SessionSpec{SessionId: "session-1"}
			if err := stream.Send(&pb.ClientFrame{Msg: &pb.ClientFrame_Start{Start: spec}}); err != nil {
				t.Fatal(err)
			}
			if err := stream.CloseSend(); err != nil {
				t.Fatal(err)
			}
			ready, err := stream.Recv()
			if err != nil || ready.GetReady().GetFps() != 25 {
				t.Fatalf("first frame = (%v, %v), want ready at 25 fps", ready, err)
			}
			frame, err := stream.Recv()
			if status.Code(err) != tc.code {
				t.Fatalf("video Recv = %v, want %v", err, tc.code)
			}
			if err != nil {
				return
			}
			if got := len(frame.GetVideo().GetData()); got != tc.size {
				t.Errorf("video size = %d, want %d", got, tc.size)
			}
			if _, err := stream.Recv(); err != io.EOF {
				t.Errorf("end of session = %v, want EOF", err)
			}
		})
	}
}
