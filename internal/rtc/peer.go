// Package rtc wraps pion WebRTC: a peer with optional video (VP8 or H264) + Opus
// audio track, and offer->answer negotiation (replaces the aiortc
// RTCManager/HumanPlayer).
package rtc

import (
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

// Peer holds a PeerConnection and its outbound sample tracks. Video is nil for audio-only peers.
type Peer struct {
	PC          *webrtc.PeerConnection
	Video       *webrtc.TrackLocalStaticSample
	Audio       *webrtc.TrackLocalStaticSample
	ExpectsData bool // audio-only offer also requests a DataChannel

	kfMu sync.Mutex
	onKF func()
}

// SetKeyframeHandler installs the callback run when the viewer asks for a
// keyframe (RTCP PLI / FIR on the video sender). Without it a lost packet
// freezes the picture until the next periodic IDR (up to a whole GOP).
func (p *Peer) SetKeyframeHandler(fn func()) {
	p.kfMu.Lock()
	p.onKF = fn
	p.kfMu.Unlock()
}

func (p *Peer) keyframeRequested() {
	p.kfMu.Lock()
	fn := p.onKF
	p.kfMu.Unlock()
	if fn != nil {
		fn()
	}
}

// New builds a PeerConnection with a video track of the given codec ("vp8" or
// "h264") + an Opus audio track added. H264 is constrained-baseline
// packetization-mode=1 — the profile Safari/iOS offers and the worker encodes.
func New(stunURLs []string, videoCodec string) (*Peer, error) {
	vcap := webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8}
	if videoCodec == "h264" {
		vcap = webrtc.RTPCodecCapability{
			MimeType:    webrtc.MimeTypeH264,
			SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
		}
	}
	return newPeer(stunURLs, &vcap)
}

// NewAudio builds an Opus-only peer with no video sender or keyframe watcher.
func NewAudio(stunURLs []string) (*Peer, error) {
	return newPeer(stunURLs, nil)
}

func newPeer(stunURLs []string, vcap *webrtc.RTPCodecCapability) (*Peer, error) {
	cfg := webrtc.Configuration{}
	if len(stunURLs) > 0 {
		cfg.ICEServers = []webrtc.ICEServer{{URLs: stunURLs}}
	}
	pc, err := newPeerConnection(cfg)
	if err != nil {
		return nil, err
	}
	p := &Peer{PC: pc}
	if vcap != nil {
		video, err := webrtc.NewTrackLocalStaticSample(*vcap, "video", "mynah")
		if err != nil {
			_ = pc.Close()
			return nil, err
		}
		vs, err := pc.AddTrack(video)
		if err != nil {
			_ = pc.Close()
			return nil, err
		}
		p.Video = video
		p.watchVideoRTCP(vs)
	}
	audio, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus}, "audio", "mynah")
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	as, err := pc.AddTrack(audio)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	p.Audio = audio
	drainRTCP(as)
	return p, nil
}

// ErrAudioOffer indicates that an audio-only channel cannot send a reply to this offer.
var ErrAudioOffer = errors.New("expected an audio-only offer that receives Opus")

// Pion can create receive transceivers from the remote SDP. Reject video
// before applying the offer, including from older visitor pages.
func (p *Peer) setAudioOffer(offer webrtc.SessionDescription) error {
	desc, err := offer.Unmarshal()
	if err != nil {
		return ErrAudioOffer
	}
	var audio, data bool
	for _, m := range desc.MediaDescriptions {
		// A bundle-only section can use port zero without being disabled.
		_, bundled := m.Attribute("bundle-only")
		_, inactive := m.Attribute("inactive")
		if inactive || (m.MediaName.Port.Value == 0 && !bundled) {
			return ErrAudioOffer
		}
		switch {
		case m.MediaName.Media == "audio" && !audio:
			audio = true
		case m.MediaName.Media == "application" && !data:
			if !slices.Equal(m.MediaName.Formats, []string{"webrtc-datachannel"}) {
				return ErrAudioOffer
			}
			data = true
		default:
			return ErrAudioOffer
		}
	}
	if !audio {
		return ErrAudioOffer
	}
	p.ExpectsData = data
	if err := p.PC.SetRemoteDescription(offer); err != nil {
		return ErrAudioOffer
	}

	// Pion resolves media- and session-level direction attributes. A remote
	// sendonly or inactive section cannot bind to our existing sender.
	tr := p.PC.GetTransceivers()
	if len(tr) != 1 || tr[0].Sender() == nil {
		return ErrAudioOffer
	}
	// The mic path also expects Opus. Keep only the negotiated Opus codec,
	// preserving the offerer's payload type, fmtp and feedback.
	for _, c := range tr[0].Sender().GetParameters().Codecs {
		if strings.EqualFold(c.MimeType, webrtc.MimeTypeOpus) && c.ClockRate == 48000 && c.Channels == 2 {
			return tr[0].SetCodecPreferences([]webrtc.RTPCodecParameters{c})
		}
	}
	return ErrAudioOffer
}

// Answer applies the remote offer and returns the local answer SDP (with ICE
// candidates gathered, since we use non-trickle signaling like the aiortc path).
func (p *Peer) Answer(offerSDP string) (string, error) {
	offer := webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerSDP}
	if p.Video == nil {
		if err := p.setAudioOffer(offer); err != nil {
			return "", err
		}
	} else if err := p.PC.SetRemoteDescription(offer); err != nil {
		return "", err
	}
	answer, err := p.PC.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	if p.Video == nil {
		// Pion can retain codec attributes on a section rejected by BUNDLE.
		// Rejecting data would also leave a greeting waiting forever for it.
		desc, err := answer.Unmarshal()
		if err != nil {
			return "", err
		}
		for _, m := range desc.MediaDescriptions {
			if m.MediaName.Port.Value == 0 {
				return "", ErrAudioOffer
			}
		}
	}
	gatherComplete := webrtc.GatheringCompletePromise(p.PC)
	if err := p.PC.SetLocalDescription(answer); err != nil {
		return "", err
	}
	<-gatherComplete
	return p.PC.LocalDescription().SDP, nil
}

func (p *Peer) Close() { _ = p.PC.Close() }

// watchVideoRTCP reads the video sender's RTCP (which also keeps pion's
// NACK/SR interceptors fed) and turns PLI / FIR into keyframe requests.
func (p *Peer) watchVideoRTCP(s *webrtc.RTPSender) {
	go func() {
		for {
			pkts, _, err := s.ReadRTCP()
			if err != nil {
				return
			}
			for _, pkt := range pkts {
				switch pkt.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					p.keyframeRequested()
				}
			}
		}
	}()
}

// drainRTCP reads (and discards) RTCP so pion interceptors (NACK/SR) function.
func drainRTCP(s *webrtc.RTPSender) {
	go func() {
		buf := make([]byte, 1500)
		for {
			if _, _, err := s.Read(buf); err != nil {
				return
			}
		}
	}()
}
