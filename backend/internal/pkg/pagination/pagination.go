package pagination

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
)

const (
	Latest  = "latest"
	Play    = "play"
	Danmaku = "danmaku"
	Hot     = "hot"
	Public  = "public"
	Mine    = "mine"
)

var ErrInvalidVideoCursor = errors.New("视频游标无效")

type VideoCursor struct {
	Sort   string   `json:"sort"`
	Scope  string   `json:"scope"`
	ID     int64    `json:"id"`
	TimeNS *int64   `json:"time_ns,omitempty"`
	Count  *int64   `json:"count,omitempty"`
	Score  *float64 `json:"rank_score,omitempty"`
}

func EncodeVideoCursor(cursor VideoCursor) (string, error) {
	if !cursor.valid() {
		return "", ErrInvalidVideoCursor
	}
	data, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func DecodeVideoCursor(token, sort, scope string) (*VideoCursor, error) {
	if token == "" {
		return nil, nil
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || base64.RawURLEncoding.EncodeToString(data) != token {
		return nil, ErrInvalidVideoCursor
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var cursor VideoCursor
	if err := decoder.Decode(&cursor); err != nil || !cursor.valid() || cursor.Sort != sort || cursor.Scope != scope {
		return nil, ErrInvalidVideoCursor
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, ErrInvalidVideoCursor
	}
	return &cursor, nil
}

func (c VideoCursor) valid() bool {
	if c.ID <= 0 || (c.Scope != Public && c.Scope != Mine) {
		return false
	}
	switch c.Sort {
	case Latest:
		return c.TimeNS != nil && c.Count == nil && c.Score == nil
	case Play, Danmaku:
		return c.Count != nil && c.TimeNS == nil && c.Score == nil
	case Hot:
		return c.Score != nil && c.TimeNS == nil && c.Count == nil && !math.IsNaN(*c.Score) && !math.IsInf(*c.Score, 0)
	default:
		return false
	}
}
