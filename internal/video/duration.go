package video

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

var ErrUnsupported = errors.New("unsupported video container")

// Duration reads the length in seconds from the container header. It supports
// MP4 (mvhd box) and AVI (avih chunk).
func Duration(path string) (float64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	switch ext := strings.ToLower(path[strings.LastIndex(path, ".")+1:]); ext {
	case "mp4", "m4v", "mov":
		return mp4Duration(file)
	case "avi":
		return aviDuration(file)
	}
	return 0, ErrUnsupported
}

func mp4Duration(r io.ReadSeeker) (float64, error) {
	end, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	moov, ok, err := findBox(r, 0, end, "moov")
	if err != nil || !ok {
		return 0, notFound(err, "moov")
	}
	mvhd, ok, err := findBox(r, moov.start, moov.end, "mvhd")
	if err != nil || !ok {
		return 0, notFound(err, "mvhd")
	}
	if _, err := r.Seek(mvhd.start, io.SeekStart); err != nil {
		return 0, err
	}
	var buf [32]byte
	n, err := io.ReadFull(r, buf[:])
	if err != nil && err != io.ErrUnexpectedEOF {
		return 0, err
	}
	var timescale uint32
	var duration uint64
	switch buf[0] {
	case 0:
		if n < 20 {
			return 0, errors.New("short mvhd box")
		}
		timescale = binary.BigEndian.Uint32(buf[12:16])
		duration = uint64(binary.BigEndian.Uint32(buf[16:20]))
	case 1:
		if n < 32 {
			return 0, errors.New("short mvhd box")
		}
		timescale = binary.BigEndian.Uint32(buf[20:24])
		duration = binary.BigEndian.Uint64(buf[24:32])
	default:
		return 0, fmt.Errorf("unknown mvhd version %d", buf[0])
	}
	if timescale == 0 {
		return 0, errors.New("mvhd timescale is zero")
	}
	return float64(duration) / float64(timescale), nil
}

type span struct{ start, end int64 }

func notFound(err error, name string) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("%s box not found", name)
}

// findBox returns the payload span of the first box called name between start and end.
func findBox(r io.ReadSeeker, start, end int64, name string) (span, bool, error) {
	for pos := start; pos+8 <= end; {
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return span{}, false, err
		}
		var header [16]byte
		if _, err := io.ReadFull(r, header[:8]); err != nil {
			return span{}, false, err
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		headerLen := int64(8)
		switch size {
		case 0:
			size = end - pos
		case 1:
			if _, err := io.ReadFull(r, header[8:16]); err != nil {
				return span{}, false, err
			}
			size = int64(binary.BigEndian.Uint64(header[8:16]))
			headerLen = 16
		}
		if size < headerLen || pos+size > end {
			return span{}, false, errors.New("corrupt box size")
		}
		if string(header[4:8]) == name {
			return span{pos + headerLen, pos + size}, true, nil
		}
		pos += size
	}
	return span{}, false, nil
}

func aviDuration(r io.Reader) (float64, error) {
	var header [56]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, err
	}
	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "AVI " || string(header[24:28]) != "avih" {
		return 0, errors.New("not an AVI header")
	}
	microsPerFrame := binary.LittleEndian.Uint32(header[32:36])
	frames := binary.LittleEndian.Uint32(header[48:52])
	return float64(microsPerFrame) * float64(frames) / 1e6, nil
}
