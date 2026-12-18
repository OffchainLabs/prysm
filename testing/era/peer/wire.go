package peer

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/golang/snappy"
)

const (
	codeSuccess        = 0
	codeInvalidRequest = 1
	codeServerError    = 2
)

func writeChunk(w io.Writer, code byte, context, ssz []byte) error {
	head := append([]byte{code}, context...)
	head = binary.AppendUvarint(head, uint64(len(ssz)))
	if _, err := w.Write(head); err != nil {
		return fmt.Errorf("write chunk header: %w", err)
	}
	sw := snappy.NewBufferedWriter(w)
	if _, err := sw.Write(ssz); err != nil {
		return fmt.Errorf("write chunk body: %w", err)
	}
	if err := sw.Close(); err != nil {
		return fmt.Errorf("flush chunk body: %w", err)
	}
	return nil
}

func readPayload(r io.Reader, maxLen uint64) ([]byte, error) {
	br := bufio.NewReader(r)
	n, err := binary.ReadUvarint(br)
	if err != nil {
		return nil, fmt.Errorf("read length: %w", err)
	}
	if n > maxLen {
		return nil, fmt.Errorf("length %d is above the limit %d", n, maxLen)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(snappy.NewReader(br), b); err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	return b, nil
}
