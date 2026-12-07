package fdbv3

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

const (
	// publishSampleRate and captureSampleRate are livekit_inference.py's
	// PUBLISH_SAMPLE_RATE and CAPTURE_SAMPLE_RATE: the input is converted to
	// 48 kHz before streaming, and its duration at that rate sets the
	// recording window, captured at 24 kHz.
	publishSampleRate = 48000
	captureSampleRate = 24000

	maxResponseBytes = 512 << 20
	maxWAVChunks     = 64
)

// wavInfo is what evaluation needs from a WAV header.
type wavInfo struct {
	format     uint16
	channels   int
	sampleRate int
	bits       int
	blockAlign int
	frames     int64
	dataOffset int64
	// dataBytes is what the file holds of the data chunk, which may be
	// less than declared for a recording cut short.
	dataBytes int64
}

// readWAVInfo parses a RIFF/WAVE header and locates its data chunk.
func readWAVInfo(name string) (wavInfo, error) {
	file, err := os.Open(name)
	if err != nil {
		return wavInfo{}, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return wavInfo{}, err
	}
	return parseWAVHeader(file, stat.Size())
}

func parseWAVHeader(reader io.Reader, size int64) (wavInfo, error) {
	buffered := bufio.NewReader(reader)
	var riff [12]byte
	if _, err := io.ReadFull(buffered, riff[:]); err != nil {
		return wavInfo{}, errors.New("not a RIFF/WAVE file")
	}
	if string(riff[0:4]) != "RIFF" || string(riff[8:12]) != "WAVE" {
		return wavInfo{}, errors.New("not a RIFF/WAVE file")
	}
	offset := int64(12)
	var info wavInfo
	haveFormat := false
	for chunk := 0; chunk < maxWAVChunks; chunk++ {
		var header [8]byte
		if _, err := io.ReadFull(buffered, header[:]); err != nil {
			return wavInfo{}, errors.New("WAV has no data chunk")
		}
		offset += 8
		id := string(header[0:4])
		length := int64(binary.LittleEndian.Uint32(header[4:8]))
		switch id {
		case "fmt ":
			if length < 16 || length > 1024 {
				return wavInfo{}, errors.New("WAV fmt chunk is malformed")
			}
			body := make([]byte, length)
			if _, err := io.ReadFull(buffered, body); err != nil {
				return wavInfo{}, errors.New("WAV fmt chunk is truncated")
			}
			info.format = binary.LittleEndian.Uint16(body[0:2])
			info.channels = int(binary.LittleEndian.Uint16(body[2:4]))
			info.sampleRate = int(binary.LittleEndian.Uint32(body[4:8]))
			info.blockAlign = int(binary.LittleEndian.Uint16(body[12:14]))
			info.bits = int(binary.LittleEndian.Uint16(body[14:16]))
			if info.channels <= 0 || info.sampleRate <= 0 || info.sampleRate > 384000 || info.blockAlign <= 0 {
				return wavInfo{}, errors.New("WAV fmt chunk has invalid values")
			}
			haveFormat = true
		case "data":
			if !haveFormat {
				return wavInfo{}, errors.New("WAV data chunk precedes its fmt chunk")
			}
			info.dataOffset = offset
			available := size - offset
			if available < 0 {
				available = 0
			}
			info.dataBytes = min(length, available)
			info.frames = info.dataBytes / int64(info.blockAlign)
			return info, nil
		default:
			if _, err := io.CopyN(io.Discard, buffered, length+length%2); err != nil {
				return wavInfo{}, errors.New("WAV chunk is truncated")
			}
		}
		offset += length + length%2
	}
	return wavInfo{}, errors.New("WAV has too many chunks before its data")
}

// recordingWindow is upstream's output buffer length: the input's duration
// after livekit_inference converts it to 48 kHz, at 24 kHz. The float
// arithmetic matches upstream's int(duration_sec * CAPTURE_SAMPLE_RATE).
func recordingWindow(input wavInfo) int {
	frames48 := float64(input.frames) * publishSampleRate / float64(input.sampleRate)
	duration := float64(int64(frames48+0.5)) / publishSampleRate
	return int(duration * captureSampleRate)
}

// windowedResponse describes the response as evaluation received it.
type windowedResponse struct {
	Recorded        bool       `json:"recorded"`
	SampleRate      int        `json:"sample_rate,omitempty"`
	RecordedSamples int64      `json:"recorded_samples"`
	WindowSamples   int        `json:"window_samples"`
	StreamStart     *time.Time `json:"stream_start,omitempty"`
	Note            string     `json:"note,omitempty"`
}

// writeResponseWindow copies the response into upstream's recording window
// at its own sample rate: its first window samples, zero-padded to the
// window. The evaluator resamples a non-24 kHz window to 24 kHz and fixes
// its length to captureWindow. Without a response it writes the window as
// silence, as upstream's zero-filled buffer would be when nothing arrives.
func writeResponseWindow(response *core.Response, input wavInfo, destination string) (windowedResponse, error) {
	captureWindow := recordingWindow(input)
	silence := func(note string) (windowedResponse, error) {
		if err := writePCM16(destination, captureSampleRate, nil, captureWindow); err != nil {
			return windowedResponse{}, err
		}
		return windowedResponse{SampleRate: captureSampleRate, WindowSamples: captureWindow, Note: note}, nil
	}
	if response == nil || response.AudioPath == "" {
		return silence("no response was recorded; scored as a silent response")
	}
	info, err := os.Lstat(response.AudioPath)
	if errors.Is(err, os.ErrNotExist) {
		return silence("the recorded response file is missing; scored as a silent response")
	}
	if err != nil {
		return windowedResponse{}, fmt.Errorf("inspect recorded response: %w", err)
	}
	if !info.Mode().IsRegular() {
		return windowedResponse{}, errors.New("recorded response is not a regular file")
	}
	if info.Size() > maxResponseBytes {
		return windowedResponse{}, fmt.Errorf("recorded response exceeds %d bytes", maxResponseBytes)
	}
	file, err := os.Open(response.AudioPath)
	if err != nil {
		return windowedResponse{}, fmt.Errorf("open recorded response: %w", err)
	}
	defer file.Close()
	header, err := parseWAVHeader(file, info.Size())
	if err != nil {
		return windowedResponse{}, fmt.Errorf("recorded response: %w", err)
	}
	if header.format != 1 || header.channels != 1 || header.bits != 16 || header.blockAlign != 2 {
		return windowedResponse{}, fmt.Errorf("recorded response must be mono PCM16, got format %d with %d channels of %d bits", header.format, header.channels, header.bits)
	}
	window := int(float64(captureWindow) * float64(header.sampleRate) / captureSampleRate)
	if header.sampleRate == captureSampleRate {
		window = captureWindow
	}
	kept := min(header.frames, int64(window))
	samples := make([]byte, kept*2)
	if _, err := file.ReadAt(samples, header.dataOffset); err != nil {
		return windowedResponse{}, fmt.Errorf("read recorded response: %w", err)
	}
	if err := writePCM16(destination, header.sampleRate, samples, window); err != nil {
		return windowedResponse{}, err
	}
	result := windowedResponse{Recorded: true, SampleRate: header.sampleRate, RecordedSamples: header.frames, WindowSamples: captureWindow}
	if !response.StreamStart.IsZero() {
		start := response.StreamStart.UTC()
		result.StreamStart = &start
	} else {
		result.Note = "the response has no stream start; tool-call times cannot be placed on the recording's timeline"
	}
	return result, nil
}

// writePCM16 writes a mono PCM16 WAV of exactly frames samples: samples
// first, then zeros.
func writePCM16(name string, rate int, samples []byte, frames int) error {
	if len(samples)/2 > frames {
		samples = samples[:frames*2]
	}
	file, err := os.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writer := bufio.NewWriter(file)
	dataBytes := uint32(frames * 2)
	header := make([]byte, 44)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], 36+dataBytes)
	copy(header[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16)
	binary.LittleEndian.PutUint16(header[20:22], 1)
	binary.LittleEndian.PutUint16(header[22:24], 1)
	binary.LittleEndian.PutUint32(header[24:28], uint32(rate))
	binary.LittleEndian.PutUint32(header[28:32], uint32(rate*2))
	binary.LittleEndian.PutUint16(header[32:34], 2)
	binary.LittleEndian.PutUint16(header[34:36], 16)
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], dataBytes)
	_, err = writer.Write(header)
	if err == nil {
		_, err = writer.Write(samples)
	}
	if err == nil {
		_, err = writer.Write(make([]byte, frames*2-len(samples)))
	}
	if err == nil {
		err = writer.Flush()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}
