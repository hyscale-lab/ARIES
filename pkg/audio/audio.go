package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

const (
	wavPCMFormat          = 1
	wavUnknownSize        = 0xffffffff
	wavHeaderSize         = 12
	wavChunkHeaderSize    = 8
	wavFormatChunkMinSize = 16

	wavRIFFChunk = "RIFF"
	wavWAVEType  = "WAVE"
	wavFmtChunk  = "fmt "
	wavDataChunk = "data"

	audioEncodingPCM16    = "pcm16"
	audioEncodingG711ULaw = "g711_ulaw"
	pcm16BytesPerSample   = 2
	ulawBytesPerSample    = 1

	ulawBias = 0x84
	ulawClip = 32635
	minPCM16 = -32768
	maxPCM16 = 32767

	// Bounds keep malformed or hostile audio metadata from driving unbounded
	// reads, allocation, or arithmetic in the harness process.
	MaxSampleRate            = 384000
	MaxPCM16Bytes            = 32 << 20
	MaxWAVBytes              = MaxPCM16Bytes + (1 << 20)
	MaxSilenceDurationMillis = 60000
)

var maxInt = int(^uint(0) >> 1)

// PreparedAudio is the gateway-ready audio payload and its wire format.
type PreparedAudio struct {
	Data           []byte
	Rate           int
	BytesPerSample int
	Encoding       string
}

// ReadWAVFilePCM16Mono reads a PCM16 mono WAV file.
func ReadWAVFilePCM16Mono(path string) ([]byte, int, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	return readWAVPCM16Mono(file)
}

// wavFormatIEEEFloat and wavFormatExtensible are the other format tags
// ReadWAVFileAsPCM16Mono accepts; an extensible file names its real format in
// the first two bytes of its subformat GUID.
const (
	wavFormatIEEEFloat  = 3
	wavFormatExtensible = 0xfffe

	wavMaskFrontLeftRight = 0x3
	wavMaskFrontCenter    = 0x4
)

// ReadWAVFileAsPCM16Mono reads integer PCM (16, 24 or 32 bit) or 32-bit float
// mono or stereo WAV and returns PCM16 mono at the file's rate, matching
// ffmpeg's "-ac 1 -acodec pcm_s16le" conversion. Benchmark recordings use these
// formats; synthesized speech is already PCM16 mono. More channels are
// refused: ffmpeg's default downmix weights them by layout (it drops LFE, for
// example), which an equal average would not reproduce.
func ReadWAVFileAsPCM16Mono(path string) ([]byte, int, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, MaxWAVBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("read WAV: %w", err)
	}
	if len(content) > MaxWAVBytes {
		return nil, 0, errors.New("WAV exceeds size bound")
	}
	if len(content) < wavHeaderSize || string(content[0:4]) != wavRIFFChunk || string(content[8:12]) != wavWAVEType {
		return nil, 0, errors.New("WAV must be RIFF/WAVE")
	}
	var fmtChunk, data []byte
	for offset := wavHeaderSize; offset+wavChunkHeaderSize <= len(content); {
		id, payload, next, err := readWAVChunk(content, offset)
		if err != nil {
			return nil, 0, err
		}
		switch id {
		case wavFmtChunk:
			fmtChunk = payload
		case wavDataChunk:
			data = payload
		}
		offset = next
	}
	if len(fmtChunk) < wavFormatChunkMinSize || data == nil {
		return nil, 0, errors.New("WAV fmt or data chunk is missing")
	}
	format := binary.LittleEndian.Uint16(fmtChunk[0:2])
	channels := int(binary.LittleEndian.Uint16(fmtChunk[2:4]))
	rate := int(binary.LittleEndian.Uint32(fmtChunk[4:8]))
	bits := int(binary.LittleEndian.Uint16(fmtChunk[14:16]))
	if format == wavFormatExtensible {
		if len(fmtChunk) < 26 {
			return nil, 0, errors.New("WAV extensible fmt chunk is too short")
		}
		// Only the plain layouts are mixed as ffmpeg mixes them: mono
		// (front centre) and stereo (front left and right), or no mask.
		mask := binary.LittleEndian.Uint32(fmtChunk[20:24])
		if mask != 0 && !(channels == 1 && mask == wavMaskFrontCenter) && !(channels == 2 && mask == wavMaskFrontLeftRight) {
			return nil, 0, fmt.Errorf("WAV channel mask %#x for %d channel(s) is unsupported; use mono or stereo", mask, channels)
		}
		format = binary.LittleEndian.Uint16(fmtChunk[24:26])
	}
	if channels > 2 {
		return nil, 0, fmt.Errorf("WAV with %d channels is unsupported; use mono or stereo", channels)
	}
	if channels < 1 || rate <= 0 || rate > MaxSampleRate {
		return nil, 0, errors.New("WAV channel count or sample rate is invalid")
	}
	// sample returns one sample at full precision on the PCM16 scale.
	var sample func([]byte) float64
	switch {
	case format == wavPCMFormat && bits == 16:
		sample = func(b []byte) float64 { return float64(int16(binary.LittleEndian.Uint16(b))) }
	case format == wavPCMFormat && bits == 24:
		sample = func(b []byte) float64 {
			return float64(int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24)) / 65536
		}
	case format == wavPCMFormat && bits == 32:
		sample = func(b []byte) float64 { return float64(int32(binary.LittleEndian.Uint32(b))) / 65536 }
	case format == wavFormatIEEEFloat && bits == 32:
		sample = func(b []byte) float64 {
			return float64(math.Float32frombits(binary.LittleEndian.Uint32(b))) * 32768
		}
	default:
		return nil, 0, fmt.Errorf("WAV format %d at %d bits is unsupported", format, bits)
	}
	frameBytes := channels * bits / 8
	frames := len(data) / frameBytes
	if frames*pcm16BytesPerSample > MaxPCM16Bytes {
		return nil, 0, errors.New("WAV data exceeds size bound")
	}
	out := make([]byte, frames*pcm16BytesPerSample)
	for frame := range frames {
		sum := 0.0
		for channel := range channels {
			offset := frame*frameBytes + channel*bits/8
			sum += sample(data[offset : offset+bits/8])
		}
		// Like ffmpeg: one channel is truncated to its top 16 bits; stereo is
		// averaged at full precision and rounded to nearest even.
		value := math.Floor(sum)
		if channels > 1 {
			value = math.RoundToEven(sum / float64(channels))
		}
		value = max(minPCM16, min(maxPCM16, value))
		binary.LittleEndian.PutUint16(out[2*frame:], uint16(int16(value)))
	}
	return out, rate, nil
}

// readWAVPCM16Mono reads a RIFF/WAVE stream and returns its raw little-endian
// PCM16 mono data plus sample rate.
func readWAVPCM16Mono(reader io.Reader) ([]byte, int, error) {
	content, err := io.ReadAll(io.LimitReader(reader, MaxWAVBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("read WAV: %w", err)
	}
	if len(content) > MaxWAVBytes {
		return nil, 0, errors.New("WAV exceeds size bound")
	}
	if len(content) < wavHeaderSize || string(content[0:4]) != wavRIFFChunk || string(content[8:12]) != wavWAVEType {
		return nil, 0, errors.New("WAV must be RIFF/WAVE")
	}
	riffSize := binary.LittleEndian.Uint32(content[4:8])
	if riffSize != wavUnknownSize && uint64(riffSize)+8 > uint64(len(content)) {
		return nil, 0, errors.New("WAV RIFF size exceeds input")
	}

	var (
		formatSeen bool
		dataSeen   bool
		format     uint16
		channels   uint16
		rate       uint32
		bits       uint16
		data       []byte
	)
	for offset := wavHeaderSize; offset+wavChunkHeaderSize <= len(content); {
		id, payload, nextOffset, err := readWAVChunk(content, offset)
		if err != nil {
			return nil, 0, err
		}
		switch id {
		case wavFmtChunk:
			if len(payload) < wavFormatChunkMinSize {
				return nil, 0, errors.New("WAV fmt chunk is too short")
			}
			formatSeen = true
			format = binary.LittleEndian.Uint16(payload[0:2])
			channels = binary.LittleEndian.Uint16(payload[2:4])
			rate = binary.LittleEndian.Uint32(payload[4:8])
			bits = binary.LittleEndian.Uint16(payload[14:16])
		case wavDataChunk:
			dataSeen = true
			data = append([]byte(nil), payload...)
		}
		offset = nextOffset
	}
	if !formatSeen {
		return nil, 0, errors.New("WAV fmt chunk is missing")
	}
	if format != wavPCMFormat {
		return nil, 0, fmt.Errorf("WAV must be PCM format 1, got %d", format)
	}
	if channels != 1 {
		return nil, 0, fmt.Errorf("WAV must be mono, got %d channel(s)", channels)
	}
	if bits != 16 {
		return nil, 0, fmt.Errorf("WAV must be 16-bit PCM, got %d-bit", bits)
	}
	if rate == 0 || rate > MaxSampleRate {
		return nil, 0, errors.New("WAV sample rate is invalid")
	}
	if !dataSeen {
		return nil, 0, errors.New("WAV data chunk is missing")
	}
	if len(data)%pcm16BytesPerSample != 0 {
		return nil, 0, errors.New("WAV PCM16 data has an odd byte length")
	}
	if len(data) > MaxPCM16Bytes {
		return nil, 0, errors.New("WAV PCM16 data exceeds size bound")
	}
	return data, int(rate), nil
}

func readWAVChunk(content []byte, offset int) (string, []byte, int, error) {
	id := string(content[offset : offset+4])
	payloadOffset := offset + wavChunkHeaderSize
	rawSize := binary.LittleEndian.Uint32(content[offset+4 : offset+8])
	size := int(rawSize)
	if rawSize == wavUnknownSize {
		size = len(content) - payloadOffset
	}
	if size < 0 || payloadOffset+size > len(content) {
		return "", nil, 0, fmt.Errorf("WAV chunk %q exceeds input", id)
	}
	nextOffset := payloadOffset + size
	if size%2 != 0 {
		nextOffset++
	}
	return id, content[payloadOffset : payloadOffset+size], nextOffset, nil
}

// SilencePCM16 returns zero-valued little-endian PCM16 silence.
func SilencePCM16(rate, durationMS int) ([]byte, error) {
	if rate <= 0 || rate > MaxSampleRate {
		return nil, errors.New("sample rate is outside the supported bound")
	}
	if durationMS < 0 {
		return nil, errors.New("duration must not be negative")
	}
	if durationMS > MaxSilenceDurationMillis {
		return nil, errors.New("silence duration exceeds supported bound")
	}
	samples := int64(rate) * int64(durationMS) / 1000
	if samples > int64(MaxPCM16Bytes/pcm16BytesPerSample) || samples > int64(maxInt/pcm16BytesPerSample) {
		return nil, errors.New("silence duration is too large")
	}
	return make([]byte, int(samples)*pcm16BytesPerSample), nil
}

// resamplePCM16 linearly resamples little-endian PCM16 audio.
func resamplePCM16(pcm []byte, srcRate, dstRate int) ([]byte, error) {
	if srcRate <= 0 || dstRate <= 0 || srcRate > MaxSampleRate || dstRate > MaxSampleRate {
		return nil, errors.New("sample rates are outside the supported bound")
	}
	if len(pcm)%pcm16BytesPerSample != 0 {
		return nil, errors.New("PCM16 input has an odd byte length")
	}
	if len(pcm) > MaxPCM16Bytes {
		return nil, errors.New("PCM16 input exceeds size bound")
	}
	if len(pcm) == 0 {
		return nil, nil
	}
	if srcRate == dstRate {
		return append([]byte(nil), pcm...), nil
	}

	inputSamples := len(pcm) / pcm16BytesPerSample
	numerator := uint64(inputSamples)*uint64(dstRate) + uint64(srcRate)/2
	outputSamples64 := numerator / uint64(srcRate)
	if outputSamples64 > uint64(MaxPCM16Bytes/pcm16BytesPerSample) || outputSamples64 > uint64(maxInt/pcm16BytesPerSample) {
		return nil, errors.New("resampled PCM16 output exceeds size bound")
	}
	outputSamples := int(outputSamples64)
	if outputSamples < 1 {
		outputSamples = 1
	}
	output := make([]byte, outputSamples*pcm16BytesPerSample)
	if inputSamples == 1 || outputSamples == 1 {
		copy(output[:pcm16BytesPerSample], pcm[:pcm16BytesPerSample])
		return output, nil
	}

	for outIndex := 0; outIndex < outputSamples; outIndex++ {
		position := float64(outIndex) * float64(inputSamples-1) / float64(outputSamples-1)
		left := int(math.Floor(position))
		right := left + 1
		if right >= inputSamples {
			right = inputSamples - 1
		}
		weight := position - float64(left)
		leftValue := float64(int16(binary.LittleEndian.Uint16(pcm[left*pcm16BytesPerSample:])))
		rightValue := float64(int16(binary.LittleEndian.Uint16(pcm[right*pcm16BytesPerSample:])))
		value := int(math.Round(leftValue + (rightValue-leftValue)*weight))
		if value < minPCM16 {
			value = minPCM16
		} else if value > maxPCM16 {
			value = maxPCM16
		}
		binary.LittleEndian.PutUint16(output[outIndex*pcm16BytesPerSample:], uint16(int16(value)))
	}
	return output, nil
}

// pcm16ToG711ULaw encodes little-endian PCM16 samples as G.711 mu-law bytes.
func pcm16ToG711ULaw(pcm []byte) ([]byte, error) {
	if len(pcm)%pcm16BytesPerSample != 0 {
		return nil, errors.New("PCM16 input has an odd byte length")
	}
	if len(pcm) > MaxPCM16Bytes {
		return nil, errors.New("PCM16 input exceeds size bound")
	}
	output := make([]byte, len(pcm)/pcm16BytesPerSample)
	for index := range output {
		sample := int(int16(binary.LittleEndian.Uint16(pcm[index*pcm16BytesPerSample:])))
		output[index] = pcm16SampleToULaw(sample)
	}
	return output, nil
}

// PrepareAudio resamples PCM16 input and encodes it for the OpenClaw Gateway.
func PrepareAudio(pcm []byte, srcRate int, encoding string, targetRate int) (PreparedAudio, error) {
	resampled, err := resamplePCM16(pcm, srcRate, targetRate)
	if err != nil {
		return PreparedAudio{}, err
	}
	switch normalizedEncoding(encoding) {
	case audioEncodingPCM16:
		return PreparedAudio{Data: resampled, Rate: targetRate, BytesPerSample: pcm16BytesPerSample, Encoding: audioEncodingPCM16}, nil
	case audioEncodingG711ULaw:
		encoded, err := pcm16ToG711ULaw(resampled)
		if err != nil {
			return PreparedAudio{}, err
		}
		return PreparedAudio{Data: encoded, Rate: targetRate, BytesPerSample: ulawBytesPerSample, Encoding: audioEncodingG711ULaw}, nil
	default:
		return PreparedAudio{}, fmt.Errorf("unsupported Gateway audio encoding %q", encoding)
	}
}

func normalizedEncoding(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "", audioEncodingPCM16, "pcm_s16le", "linear16":
		return audioEncodingPCM16
	case audioEncodingG711ULaw, "ulaw", "mulaw", "mu-law":
		return audioEncodingG711ULaw
	default:
		return normalized
	}
}

func pcm16SampleToULaw(sample int) byte {
	sign := 0
	if sample < 0 {
		sign = 0x80
		sample = -sample
	}
	if sample > ulawClip {
		sample = ulawClip
	}
	sample += ulawBias

	exponent := 7
	exponentMask := 0x4000
	for exponent > 0 && sample&exponentMask == 0 {
		exponent--
		exponentMask >>= 1
	}
	mantissa := (sample >> (exponent + 3)) & 0x0f
	return byte(^(sign | exponent<<4 | mantissa) & 0xff)
}

// EncodeWAVPCM16Mono wraps little-endian PCM16 mono samples in a RIFF/WAVE
// container at rate.
func EncodeWAVPCM16Mono(pcm []byte, rate int) ([]byte, error) {
	if rate <= 0 || rate > MaxSampleRate {
		return nil, fmt.Errorf("WAV sample rate %d is out of range", rate)
	}
	if len(pcm)%pcm16BytesPerSample != 0 || len(pcm) > MaxPCM16Bytes {
		return nil, errors.New("WAV PCM16 payload size is invalid")
	}
	out := make([]byte, 0, 44+len(pcm))
	le32 := func(v uint32) { out = append(out, byte(v), byte(v>>8), byte(v>>16), byte(v>>24)) }
	le16 := func(v uint16) { out = append(out, byte(v), byte(v>>8)) }
	out = append(out, wavRIFFChunk...)
	le32(uint32(36 + len(pcm)))
	out = append(out, wavWAVEType...)
	out = append(out, wavFmtChunk...)
	le32(wavFormatChunkMinSize)
	le16(wavPCMFormat)
	le16(1)
	le32(uint32(rate))
	le32(uint32(rate * pcm16BytesPerSample))
	le16(pcm16BytesPerSample)
	le16(16)
	out = append(out, wavDataChunk...)
	le32(uint32(len(pcm)))
	return append(out, pcm...), nil
}
