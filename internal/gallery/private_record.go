package gallery

import (
	"encoding/json"
	"errors"
)

// The on-disk limit applies to encoded JSON, not to unescaped path strings.
// Root, directory and relative path are each bounded at 4096 bytes. The
// joined destination can reach 8193 bytes, plus a collision suffix. Even
// sixfold JSON escaping leaves room for names and completion/ack fields.
// This also admits valid records written by older versions above 16 KiB.
const privateRecordMaxBytes = 128 << 10

func marshalPrivateRecord(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(data) > privateRecordMaxBytes {
		return nil, errors.New("Private record exceeds size limit")
	}
	return data, nil
}
