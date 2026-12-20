package video

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func box(name string, payload []byte) []byte {
	out := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(out, uint32(8+len(payload)))
	copy(out[4:], name)
	return append(out, payload...)
}

func mvhdV0(timescale, duration uint32) []byte {
	payload := make([]byte, 100)
	binary.BigEndian.PutUint32(payload[12:], timescale)
	binary.BigEndian.PutUint32(payload[16:], duration)
	return box("mvhd", payload)
}

func mvhdV1(timescale uint32, duration uint64) []byte {
	payload := make([]byte, 112)
	payload[0] = 1
	binary.BigEndian.PutUint32(payload[20:], timescale)
	binary.BigEndian.PutUint64(payload[24:], duration)
	return box("mvhd", payload)
}

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMP4DurationMoovAfterMdat(t *testing.T) {
	data := append(box("ftyp", []byte("isom0000")), box("mdat", make([]byte, 500))...)
	data = append(data, box("moov", append(box("free", []byte{1, 2}), mvhdV0(1000, 215500)...))...)
	got, err := Duration(write(t, "a.MP4", data))
	if err != nil || got != 215.5 {
		t.Fatalf("Duration = %v, %v; want 215.5", got, err)
	}
}

func TestMP4Version1(t *testing.T) {
	data := append(box("ftyp", []byte("isom0000")), box("moov", mvhdV1(600, 600*90))...)
	got, err := Duration(write(t, "a.mp4", data))
	if err != nil || got != 90 {
		t.Fatalf("Duration = %v, %v; want 90", got, err)
	}
}

func TestMP4WithoutMoovFails(t *testing.T) {
	if _, err := Duration(write(t, "a.mp4", box("ftyp", []byte("isom0000")))); err == nil {
		t.Fatal("expected error")
	}
	if _, err := Duration(write(t, "b.mp4", []byte("garbage"))); err == nil {
		t.Fatal("expected error for garbage")
	}
}

func TestAVIDuration(t *testing.T) {
	data := make([]byte, 128)
	copy(data[0:], "RIFF")
	copy(data[8:], "AVI ")
	copy(data[12:], "LIST")
	copy(data[20:], "hdrl")
	copy(data[24:], "avih")
	binary.LittleEndian.PutUint32(data[28:], 56)
	binary.LittleEndian.PutUint32(data[32:], 40000)
	binary.LittleEndian.PutUint32(data[48:], 5000)
	got, err := Duration(write(t, "a.avi", data))
	if err != nil || got != 200 {
		t.Fatalf("Duration = %v, %v; want 200", got, err)
	}
}

func TestUnsupported(t *testing.T) {
	if _, err := Duration(write(t, "a.wmv", []byte("x"))); err != ErrUnsupported {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}
