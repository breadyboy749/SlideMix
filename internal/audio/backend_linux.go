//go:build linux

package audio

import (
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/jfreymuth/pulse/proto"
)

const (
	defaultSink   = "@DEFAULT_SINK@"
	defaultSource = "@DEFAULT_SOURCE@"
)

// LockThread is a no-op on Linux; the PulseAudio client has no thread affinity.
func LockThread() (unlock func(), err error) {
	return func() {}, nil
}

// ForegroundProcessNames is only implemented on Windows.
func ForegroundProcessNames() []string { return nil }

type pulseBackend struct {
	client *proto.Client
	conn   net.Conn
}

// New connects to the PulseAudio (or pipewire-pulse) server of the current user.
func New() (Backend, error) {
	client, conn, err := proto.Connect(serverAddress())
	if err != nil {
		return nil, fmt.Errorf("connect to PulseAudio/PipeWire: %w", err)
	}
	req := proto.SetClientName{Props: proto.PropList{
		"application.name": proto.PropListString("SlideMix"),
	}}
	if err := client.Request(&req, &proto.SetClientNameReply{}); err != nil {
		conn.Close()
		return nil, fmt.Errorf("register with PulseAudio/PipeWire: %w", err)
	}
	return &pulseBackend{client: client, conn: conn}, nil
}

// serverAddress returns "" (let the library use PULSE_SERVER or
// $XDG_RUNTIME_DIR/pulse/native) unless XDG_RUNTIME_DIR is missing, as can
// happen when launched from some autostart mechanisms; then it uses the
// standard per-user runtime directory.
func serverAddress() string {
	if _, ok := os.LookupEnv("PULSE_SERVER"); ok || os.Getenv("XDG_RUNTIME_DIR") != "" {
		return ""
	}
	return fmt.Sprintf("unix:/run/user/%d/pulse/native", os.Getuid())
}

func (b *pulseBackend) Close() error { return b.conn.Close() }

func (b *pulseBackend) Sessions() ([]Session, error) {
	var out []Session

	// Default devices are addressed by the special names @DEFAULT_SINK@ and
	// @DEFAULT_SOURCE@, so they follow the default even if it changes later.
	var sink proto.GetSinkInfoReply
	if err := b.client.Request(&proto.GetSinkInfo{SinkIndex: proto.Undefined, SinkName: defaultSink}, &sink); err != nil {
		return nil, fmt.Errorf("get default output: %w", err)
	}
	out = append(out, &pulseSession{b: b, key: KeyMaster, kind: KindMaster, target: sinkTarget, name: defaultSink, index: proto.Undefined, channels: len(sink.ChannelVolumes)})

	var source proto.GetSourceInfoReply
	if err := b.client.Request(&proto.GetSourceInfo{SourceIndex: proto.Undefined, SourceName: defaultSource}, &source); err == nil {
		out = append(out, &pulseSession{b: b, key: KeyMic, kind: KindMic, target: sourceTarget, name: defaultSource, index: proto.Undefined, channels: len(source.ChannelVolumes)})
	} // no input device is fine

	// Every output and input device by its description, e.g. "Built-in Audio Analog Stereo".
	var sinks proto.GetSinkInfoListReply
	if err := b.client.Request(&proto.GetSinkInfoList{}, &sinks); err != nil {
		return nil, fmt.Errorf("list outputs: %w", err)
	}
	for _, s := range sinks {
		if desc := deviceName(s.Properties, s.SinkName); desc != "" {
			out = append(out, &pulseSession{b: b, key: desc, kind: KindDevice, target: sinkTarget, index: s.SinkIndex, channels: len(s.ChannelVolumes)})
		}
	}
	var sources proto.GetSourceInfoListReply
	if err := b.client.Request(&proto.GetSourceInfoList{}, &sources); err != nil {
		return nil, fmt.Errorf("list inputs: %w", err)
	}
	for _, s := range sources {
		if s.MonitorSourceIndex != proto.Undefined {
			continue // "Monitor of ..." loopback sources are not real inputs
		}
		if desc := deviceName(s.Properties, s.SourceName); desc != "" {
			out = append(out, &pulseSession{b: b, key: desc, kind: KindDevice, target: sourceTarget, index: s.SourceIndex, channels: len(s.ChannelVolumes)})
		}
	}

	// Application playback streams, keyed by executable name (e.g. "firefox").
	var inputs proto.GetSinkInputInfoListReply
	if err := b.client.Request(&proto.GetSinkInputInfoList{}, &inputs); err != nil {
		return nil, fmt.Errorf("list playback streams: %w", err)
	}
	for _, in := range inputs {
		name := appName(in.Properties)
		// Servers that report the volume flags mark fixed-volume streams as
		// readable but not writable; skip those.
		if name == "" || (in.VolumeReadable && !in.VolumeWritable) {
			continue
		}
		out = append(out, &pulseSession{b: b, key: name, kind: KindApp, target: streamTarget, index: in.SinkInputIndex, channels: len(in.ChannelVolumes)})
	}
	return out, nil
}

func prop(p proto.PropList, key string) string {
	v, ok := p[key]
	if !ok {
		return ""
	}
	return strings.TrimSpace(v.String())
}

func deviceName(p proto.PropList, fallback string) string {
	if d := prop(p, "device.description"); d != "" {
		return strings.ToLower(d)
	}
	return strings.ToLower(fallback)
}

func appName(p proto.PropList) string {
	if bin := prop(p, "application.process.binary"); bin != "" {
		return strings.ToLower(bin)
	}
	// Flatpak/sandboxed apps may hide the binary; fall back to the app name.
	return strings.ToLower(prop(p, "application.name"))
}

type targetType int

const (
	sinkTarget targetType = iota
	sourceTarget
	streamTarget
)

type pulseSession struct {
	b        *pulseBackend
	key      string
	kind     Kind
	target   targetType
	name     string // used instead of index when set (default devices)
	index    uint32
	channels int
}

func (s *pulseSession) Key() string { return s.key }
func (s *pulseSession) Kind() Kind  { return s.kind }

func (s *pulseSession) SetVolume(v float32) error {
	n := s.channels
	if n <= 0 {
		n = 2
	}
	vol := proto.Volume(float64(clamp(v)) * float64(proto.VolumeNorm))
	cv := make(proto.ChannelVolumes, n)
	for i := range cv {
		cv[i] = vol
	}

	var req proto.RequestArgs
	switch s.target {
	case sinkTarget:
		req = &proto.SetSinkVolume{SinkIndex: s.index, SinkName: s.name, ChannelVolumes: cv}
	case sourceTarget:
		req = &proto.SetSourceVolume{SourceIndex: s.index, SourceName: s.name, ChannelVolumes: cv}
	default:
		req = &proto.SetSinkInputVolume{SinkInputIndex: s.index, ChannelVolumes: cv}
	}
	if err := s.b.client.Request(req, nil); err != nil {
		return fmt.Errorf("set volume of %q: %w", s.key, err)
	}
	return nil
}
