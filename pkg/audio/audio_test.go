package audio

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadWAVPCM16MonoAcceptsChunkedPCM(t *testing.T) {
	pcm := []byte{0x01, 0x00, 0x02, 0x00, 0xff, 0x7f, 0x00, 0x80}
	wav := testWAV(t, 24000, 1, 16, 1, pcm, true)

	got, rate, err := readWAVPCM16Mono(bytes.NewReader(wav))
	if err != nil {
		t.Fatalf("ReadWAVPCM16Mono returned error: %v", err)
	}
	if rate != 24000 {
		t.Fatalf("rate = %d, want 24000", rate)
	}
	if !bytes.Equal(got, pcm) {
		t.Fatalf("pcm = %v, want %v", got, pcm)
	}
}

func TestReadWAVPCM16MonoAcceptsUnknownStreamingSizes(t *testing.T) {
	pcm := []byte{0x01, 0x00, 0x02, 0x00, 0x03, 0x00, 0x04, 0x00}
	wav := testWAVWithUnknownSizes(t, 24000, pcm)

	got, rate, err := readWAVPCM16Mono(bytes.NewReader(wav))
	if err != nil {
		t.Fatalf("ReadWAVPCM16Mono returned error: %v", err)
	}
	if rate != 24000 {
		t.Fatalf("rate = %d, want 24000", rate)
	}
	if !bytes.Equal(got, pcm) {
		t.Fatalf("pcm = %v, want %v", got, pcm)
	}
}

func TestReadWAVPCM16MonoRejectsUnsupportedFormats(t *testing.T) {
	tests := []struct {
		name string
		wav  []byte
		want string
	}{
		{name: "compressed", wav: testWAV(t, 24000, 1, 16, 7, []byte{0, 0}, false), want: "PCM"},
		{name: "stereo", wav: testWAV(t, 24000, 2, 16, 1, []byte{0, 0, 0, 0}, false), want: "mono"},
		{name: "eight bit", wav: testWAV(t, 24000, 1, 8, 1, []byte{0}, false), want: "16-bit"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := readWAVPCM16Mono(bytes.NewReader(test.wav))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want containing %q", err, test.want)
			}
		})
	}
}

func TestSilencePCM16(t *testing.T) {
	got, err := SilencePCM16(24000, 50)
	if err != nil {
		t.Fatalf("SilencePCM16 returned error: %v", err)
	}
	if len(got) != 2400 {
		t.Fatalf("len = %d, want 2400", len(got))
	}
	if !bytes.Equal(got, make([]byte, 2400)) {
		t.Fatalf("silence contains nonzero bytes")
	}
}

func TestResamplePCM16PreservesEndpointsAndRejectsInvalidInput(t *testing.T) {
	input := pcm16Bytes(-32768, -16384, 0, 16384, 32767)
	got, err := resamplePCM16(input, 5, 3)
	if err != nil {
		t.Fatalf("ResamplePCM16 returned error: %v", err)
	}
	want := pcm16Bytes(-32768, 0, 32767)
	if !bytes.Equal(got, want) {
		t.Fatalf("resampled = %v, want %v", decodePCM16(t, got), decodePCM16(t, want))
	}

	if _, err := resamplePCM16([]byte{1}, 24000, 16000); err == nil || !strings.Contains(err.Error(), "odd") {
		t.Fatalf("odd input error = %v, want odd length rejection", err)
	}
}

func TestPCM16ToG711ULawKnownPoints(t *testing.T) {
	got, err := pcm16ToG711ULaw(pcm16Bytes(-32768, 0, 32767))
	if err != nil {
		t.Fatalf("PCM16ToG711ULaw returned error: %v", err)
	}
	want := []byte{0x00, 0xff, 0x80}
	if !bytes.Equal(got, want) {
		t.Fatalf("ulaw = %#v, want %#v", got, want)
	}
}

func TestPrepareAudioResamplesAndEncodes(t *testing.T) {
	prepared, err := PrepareAudio(pcm16Bytes(0, 32767), 2, "mulaw", 1)
	if err != nil {
		t.Fatalf("PrepareAudio returned error: %v", err)
	}
	if prepared.Rate != 1 || prepared.BytesPerSample != 1 || prepared.Encoding != "g711_ulaw" {
		t.Fatalf("prepared metadata = %#v", prepared)
	}
	if !bytes.Equal(prepared.Data, []byte{0xff}) {
		t.Fatalf("prepared data = %#v, want %#v", prepared.Data, []byte{0xff})
	}
}

func TestAudioBoundsRejectHugeRatesOutputsAndSilence(t *testing.T) {
	if _, err := resamplePCM16(pcm16Bytes(1), MaxSampleRate+1, 24000); err == nil || !strings.Contains(err.Error(), "bound") {
		t.Fatalf("huge source rate error = %v", err)
	}
	// A small input can still imply an enormous output when metadata claims a
	// one-hertz source. Reject it before allocating the derived output buffer.
	if _, err := resamplePCM16(make([]byte, 200), 1, MaxSampleRate); err == nil || !strings.Contains(err.Error(), "output exceeds") {
		t.Fatalf("huge resample output error = %v", err)
	}
	if _, err := SilencePCM16(MaxSampleRate, MaxSilenceDurationMillis+1); err == nil || !strings.Contains(err.Error(), "duration") {
		t.Fatalf("huge silence error = %v", err)
	}
	wav := testWAV(t, MaxSampleRate+1, 1, 16, 1, []byte{0, 0}, false)
	if _, _, err := readWAVPCM16Mono(bytes.NewReader(wav)); err == nil || !strings.Contains(err.Error(), "sample rate") {
		t.Fatalf("huge WAV rate error = %v", err)
	}
}

func pcm16Bytes(values ...int16) []byte {
	var out bytes.Buffer
	for _, value := range values {
		_ = binary.Write(&out, binary.LittleEndian, value)
	}
	return out.Bytes()
}

func decodePCM16(t *testing.T, content []byte) []int16 {
	t.Helper()
	if len(content)%2 != 0 {
		t.Fatalf("odd pcm length %d", len(content))
	}
	out := make([]int16, len(content)/2)
	for index := range out {
		out[index] = int16(binary.LittleEndian.Uint16(content[index*2:]))
	}
	return out
}

func testWAV(t *testing.T, rate, channels, bits, format int, pcm []byte, withJunk bool) []byte {
	t.Helper()
	var chunks bytes.Buffer
	writeChunk := func(id string, payload []byte) {
		chunks.WriteString(id)
		_ = binary.Write(&chunks, binary.LittleEndian, uint32(len(payload)))
		chunks.Write(payload)
		if len(payload)%2 != 0 {
			chunks.WriteByte(0)
		}
	}
	var fmtChunk bytes.Buffer
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint16(format))
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint32(rate))
	byteRate := rate * channels * bits / 8
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint32(byteRate))
	blockAlign := channels * bits / 8
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint16(bits))
	writeChunk("fmt ", fmtChunk.Bytes())
	if withJunk {
		writeChunk("JUNK", []byte{1, 2, 3})
	}
	writeChunk("data", pcm)

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(4+chunks.Len()))
	out.WriteString("WAVE")
	out.Write(chunks.Bytes())
	return out.Bytes()
}

func testWAVWithUnknownSizes(t *testing.T, rate int, pcm []byte) []byte {
	t.Helper()
	var fmtChunk bytes.Buffer
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint16(1))
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint16(1))
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint32(rate))
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint32(rate*2))
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint16(2))
	_ = binary.Write(&fmtChunk, binary.LittleEndian, uint16(16))

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(wavUnknownSize))
	out.WriteString("WAVE")
	out.WriteString("fmt ")
	_ = binary.Write(&out, binary.LittleEndian, uint32(fmtChunk.Len()))
	out.Write(fmtChunk.Bytes())
	out.WriteString("data")
	_ = binary.Write(&out, binary.LittleEndian, uint32(wavUnknownSize))
	out.Write(pcm)
	return out.Bytes()
}

func TestEncodeWAVPCM16MonoRoundTrips(t *testing.T) {
	pcm := []byte{1, 0, 0xff, 0x7f, 0, 0x80}
	encoded, err := EncodeWAVPCM16Mono(pcm, 24000)
	if err != nil {
		t.Fatal(err)
	}
	decoded, rate, err := readWAVPCM16Mono(bytes.NewReader(encoded))
	if err != nil || rate != 24000 || !bytes.Equal(decoded, pcm) {
		t.Fatalf("round trip = %v, %d, %v", decoded, rate, err)
	}
	if _, err := EncodeWAVPCM16Mono([]byte{1}, 24000); err == nil {
		t.Fatal("odd-length PCM was accepted")
	}
}

func writeWAV(t *testing.T, format uint16, channels, rate, bits int, data []byte) string {
	t.Helper()
	var out bytes.Buffer
	le := func(v any) { _ = binary.Write(&out, binary.LittleEndian, v) }
	out.WriteString("RIFF")
	le(uint32(36 + len(data)))
	out.WriteString("WAVEfmt ")
	le(uint32(16))
	le(format)
	le(uint16(channels))
	le(uint32(rate))
	le(uint32(rate * channels * bits / 8))
	le(uint16(channels * bits / 8))
	le(uint16(bits))
	out.WriteString("data")
	le(uint32(len(data)))
	out.Write(data)
	path := filepath.Join(t.TempDir(), "in.wav")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadWAVFileAsPCM16MonoConvertsBenchmarkFormats(t *testing.T) {
	pcm16 := func(values ...int16) []byte {
		out := make([]byte, 2*len(values))
		for i, v := range values {
			binary.LittleEndian.PutUint16(out[2*i:], uint16(v))
		}
		return out
	}
	// 32-bit stereo: frames (0x10000000, 0x30000000) and (-0x10000000, -0x10000000).
	s32 := new(bytes.Buffer)
	for _, v := range []int32{0x10000000, 0x30000000, -0x10000000, -0x10000000} {
		_ = binary.Write(s32, binary.LittleEndian, v)
	}
	float := new(bytes.Buffer)
	for _, v := range []float32{0.5, -1} {
		_ = binary.Write(float, binary.LittleEndian, v)
	}
	for name, tc := range map[string]struct {
		path string
		want []byte
		rate int
	}{
		"pcm16 mono":   {writeWAV(t, 1, 1, 16000, 16, pcm16(1, -2)), pcm16(1, -2), 16000},
		"pcm32 stereo": {writeWAV(t, 1, 2, 48000, 32, s32.Bytes()), pcm16(0x2000, -0x1000), 48000},
		"pcm24 mono":   {writeWAV(t, 1, 1, 48000, 24, []byte{0x00, 0x34, 0x12, 0x00, 0x00, 0x80}), pcm16(0x1234, -0x8000), 48000},
		"float32 mono": {writeWAV(t, 3, 1, 24000, 32, float.Bytes()), pcm16(16384, -32768), 24000},
	} {
		got, rate, err := ReadWAVFileAsPCM16Mono(tc.path)
		if err != nil || rate != tc.rate || !bytes.Equal(got, tc.want) {
			t.Errorf("%s: got %v at %d, %v; want %v", name, got, rate, err, tc.want)
		}
	}
	if _, _, err := ReadWAVFileAsPCM16Mono(writeWAV(t, 1, 1, 16000, 8, []byte{1, 2})); err == nil {
		t.Error("8-bit PCM was accepted")
	}
}

func TestReadWAVFileAsPCM16MonoRefusesLayoutsItCannotMixLikeFFmpeg(t *testing.T) {
	// 5.1 PCM16: one frame whose only non-zero sample is LFE. ffmpeg's default
	// mono mix drops LFE; an equal average would not.
	frame := make([]byte, 12)
	binary.LittleEndian.PutUint16(frame[6:], 12000)
	if _, _, err := ReadWAVFileAsPCM16Mono(writeWAV(t, 1, 6, 48000, 16, frame)); err == nil || !strings.Contains(err.Error(), "6 channels") {
		t.Fatalf("5.1 WAV error %v", err)
	}
	stereo := []byte{0x10, 0x00, 0x30, 0x00}
	for name, tc := range map[string]struct {
		mask   uint32
		accept bool
	}{
		"stereo front left and right": {0x3, true},
		"stereo without mask":         {0, true},
		"front left and LFE":          {0x9, false},
	} {
		_, _, err := ReadWAVFileAsPCM16Mono(writeExtensibleWAV(t, 2, tc.mask, 16, stereo))
		if (err == nil) != tc.accept {
			t.Errorf("%s: error %v, accept %v", name, err, tc.accept)
		}
	}
	if got, _, err := ReadWAVFileAsPCM16Mono(writeExtensibleWAV(t, 1, 0x4, 16, []byte{0x34, 0x12})); err != nil || !bytes.Equal(got, []byte{0x34, 0x12}) {
		t.Errorf("mono front centre: %v, %v", got, err)
	}
}

// writeExtensibleWAV writes WAVE_FORMAT_EXTENSIBLE integer PCM with a channel mask.
func writeExtensibleWAV(t *testing.T, channels int, mask uint32, bits int, data []byte) string {
	t.Helper()
	var out bytes.Buffer
	le := func(v any) { _ = binary.Write(&out, binary.LittleEndian, v) }
	rate := 16000
	out.WriteString("RIFF")
	le(uint32(60 + len(data)))
	out.WriteString("WAVEfmt ")
	le(uint32(40))
	le(uint16(0xfffe))
	le(uint16(channels))
	le(uint32(rate))
	le(uint32(rate * channels * bits / 8))
	le(uint16(channels * bits / 8))
	le(uint16(bits))
	le(uint16(22))
	le(uint16(bits))
	le(mask)
	// KSDATAFORMAT_SUBTYPE_PCM
	out.Write([]byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71})
	out.WriteString("data")
	le(uint32(len(data)))
	out.Write(data)
	path := filepath.Join(t.TempDir(), "extensible.wav")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
