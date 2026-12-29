package rtc

import (
	"errors"
	"strings"
	"testing"

	"github.com/pion/webrtc/v4"
)

func audioOffer(t *testing.T, direction webrtc.RTPTransceiverDirection, data bool) string {
	t.Helper()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: direction}); err != nil {
		t.Fatal(err)
	}
	if data {
		if _, err := pc.CreateDataChannel("chat", nil); err != nil {
			t.Fatal(err)
		}
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	return offer.SDP
}

func TestAudioPeer(t *testing.T) {
	for _, tc := range []struct {
		name          string
		offer, answer webrtc.RTPTransceiverDirection
		data          bool
	}{
		{"lab", webrtc.RTPTransceiverDirectionRecvonly, webrtc.RTPTransceiverDirectionSendonly, true},
		{"mic", webrtc.RTPTransceiverDirectionSendrecv, webrtc.RTPTransceiverDirectionSendrecv, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewAudio(nil)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			// Opus can be offered with a different payload type from Pion's default.
			offer := audioOffer(t, tc.offer, tc.data)
			offer = strings.NewReplacer(" 111 ", " 109 ", ":111 ", ":109 ").Replace(offer)
			if _, err := p.Answer(offer); err != nil {
				t.Fatal(err)
			}
			tr := p.PC.GetTransceivers()
			if len(tr) != 1 || tr[0].Sender().Track() != p.Audio || p.Video != nil ||
				tr[0].Direction() != tc.answer || p.ExpectsData != tc.data {
				t.Fatal("unexpected audio peer tracks, direction or data channel")
			}
			codecs := tr[0].Sender().GetParameters().Codecs
			if len(codecs) != 1 || codecs[0].MimeType != webrtc.MimeTypeOpus || codecs[0].PayloadType != 109 {
				t.Fatalf("expected only the offered Opus payload type, got %+v", codecs)
			}
		})
	}
}

func TestAudioPeerRejectsIncompatibleOffers(t *testing.T) {
	sdp := audioOffer(t, webrtc.RTPTransceiverDirectionRecvonly, true)
	pre, media, _ := strings.Cut(sdp, "m=audio")
	audio, data, _ := strings.Cut(media, "m=application")
	for name, bad := range map[string]string{
		"malformed":        "bad SDP",
		"data only":        pre + "m=application" + data,
		"two data":         sdp + "m=application" + data,
		"invalid data":     strings.Replace(sdp, "webrtc-datachannel", "unknown", 1),
		"inactive data":    sdp + "a=inactive\r\n",
		"rejected data":    strings.Replace(sdp, "BUNDLE 0 1", "BUNDLE 0", 1),
		"two audio":        sdp + "m=audio" + audio,
		"video":            sdp + "m=video" + audio,
		"disabled":         strings.Replace(sdp, "m=audio 9 ", "m=audio 0 ", 1),
		"sendonly":         strings.Replace(sdp, "a=recvonly", "a=sendonly", 1),
		"inactive":         strings.Replace(sdp, "a=recvonly", "a=inactive", 1),
		"session sendonly": pre + "a=sendonly\r\nm=audio" + strings.Replace(media, "a=recvonly\r\n", "", 1),
		"no opus":          strings.ReplaceAll(sdp, "opus/48000", "unknown/48000"),
		"wrong rate":       strings.ReplaceAll(sdp, "opus/48000", "opus/16000"),
		"missing mid":      strings.Replace(sdp, "a=mid:", "a=x-mid:", 1),
		"rejected audio":   strings.Replace(sdp, "BUNDLE 0 1", "BUNDLE 1", 1),
	} {
		t.Run(name, func(t *testing.T) {
			p, err := NewAudio(nil)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if _, err := p.Answer(bad); !errors.Is(err, ErrAudioOffer) {
				t.Fatalf("expected ErrAudioOffer, got %v", err)
			}
			if p.PC.LocalDescription() != nil {
				t.Fatal("applied incompatible answer")
			}
		})
	}
}

func TestWorkerPeerTracks(t *testing.T) {
	for codec, want := range map[string]string{"": webrtc.MimeTypeVP8, "h264": webrtc.MimeTypeH264} {
		p, err := New(nil, codec)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		tr := p.PC.GetTransceivers()
		if len(tr) != 2 || tr[0].Sender().Track() != p.Video || tr[1].Sender().Track() != p.Audio ||
			p.Video.Codec().MimeType != want || p.Audio.Codec().MimeType != webrtc.MimeTypeOpus {
			t.Errorf("worker peer lost its %s + Opus tracks", want)
		}
	}
}
