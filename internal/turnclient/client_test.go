package turnclient

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"

	pb "mynah/gen/go/proto/turn/v1"
)

type fakeDetector struct {
	health  *pb.HealthReply
	predict *pb.PredictReply
	err     error

	ctx context.Context
	req *pb.PredictRequest
}

func (f *fakeDetector) Health(ctx context.Context, _ *pb.HealthRequest, _ ...grpc.CallOption) (*pb.HealthReply, error) {
	f.ctx = ctx
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return f.health, f.err
}

func (f *fakeDetector) Predict(ctx context.Context, req *pb.PredictRequest, _ ...grpc.CallOption) (*pb.PredictReply, error) {
	f.ctx, f.req = ctx, req
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return f.predict, f.err
}

func TestHealth(t *testing.T) {
	for _, tc := range []struct {
		label, detail string
		ready         bool
	}{
		{"ready", "model loaded", true},
		{"unavailable", "loading weights", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f := &fakeDetector{health: &pb.HealthReply{Ready: tc.ready, Detail: tc.detail}}
			c := &Client{td: f}
			ctx := t.Context()
			ready, detail, err := c.Health(ctx)
			if f.ctx != ctx {
				t.Error("Health did not forward the caller's context")
			}
			if ready != tc.ready || detail != tc.detail || err != nil {
				t.Errorf("Health = (%t, %q, %v), want (%t, %q, nil)", ready, detail, err, tc.ready, tc.detail)
			}
		})
	}
}

func TestPredict(t *testing.T) {
	const pcm = "\x00\x00\x80\xbf\xff\xff\x7f\x3f"
	// Both worker decisions disagree with applying a 0.5 threshold locally.
	for _, tc := range []struct {
		lang string
		prob float32
		end  bool
	}{
		{"zh", 0.91, false},
		{"en", 0.12, true},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			f := &fakeDetector{predict: &pb.PredictReply{EotProb: tc.prob, EndOfTurn: tc.end}}
			c := &Client{td: f}
			ctx := t.Context()
			prob, end, err := c.Predict(ctx, []byte(pcm), tc.lang)
			if f.ctx != ctx || string(f.req.GetAudioPcm()) != pcm || f.req.GetLanguage() != tc.lang {
				t.Errorf("Predict forwarded context = %t, request = %v", f.ctx == ctx, f.req)
			}
			if prob != tc.prob || end != tc.end || err != nil {
				t.Errorf("Predict = (%v, %t, %v), want (%v, %t, nil)", prob, end, err, tc.prob, tc.end)
			}
		})
	}
}

func TestRPCErrors(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	rpcErr := errors.New("worker unavailable")
	for _, tc := range []struct {
		label        string
		ctx          context.Context
		rpcErr, want error
	}{
		{"RPC error", t.Context(), rpcErr, rpcErr},
		{"canceled", canceled, nil, context.Canceled},
	} {
		t.Run(tc.label, func(t *testing.T) {
			// Even a populated reply must be discarded on RPC failure.
			f := &fakeDetector{
				health:  &pb.HealthReply{Ready: true, Detail: "loaded"},
				predict: &pb.PredictReply{EotProb: 0.9, EndOfTurn: true},
				err:     tc.rpcErr,
			}
			c := &Client{td: f}
			if ready, detail, err := c.Health(tc.ctx); ready || detail != "" || err != tc.want {
				t.Errorf("Health = (%t, %q, %v), want (false, empty, %v)", ready, detail, err, tc.want)
			}
			if prob, end, err := c.Predict(tc.ctx, nil, ""); prob != 0 || end || err != tc.want {
				t.Errorf("Predict = (%v, %t, %v), want (0, false, %v)", prob, end, err, tc.want)
			}
		})
	}
}
