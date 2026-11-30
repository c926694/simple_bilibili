package pagination

import (
	"encoding/base64"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestVideoCursorRoundTrip(t *testing.T) {
	stamp := time.Unix(1_800_000_000, 123).UnixNano()
	count := int64(9007199254740999)
	zero := int64(0)
	score := 19.125
	const id int64 = 9007199254740993
	for _, want := range []VideoCursor{
		{Sort: Latest, Scope: Public, ID: id, TimeNS: &stamp},
		{Sort: Latest, Scope: Mine, ID: id, TimeNS: &stamp},
		{Sort: Play, Scope: Public, ID: id, Count: &count},
		{Sort: Danmaku, Scope: Mine, ID: id, Count: &zero},
		{Sort: Hot, Scope: Public, ID: id, Score: &score},
	} {
		token, err := EncodeVideoCursor(want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeVideoCursor(token, want.Sort, want.Scope)
		if err != nil || !reflect.DeepEqual(got, &want) {
			t.Fatalf("游标往返校验失败，得到 %+v，错误 %v", got, err)
		}
	}
	if cursor, err := DecodeVideoCursor("", Latest, Public); err != nil || cursor != nil {
		t.Fatalf("空游标应表示首页，得到 %+v，错误 %v", cursor, err)
	}
}

func TestDecodeInvalidVideoCursor(t *testing.T) {
	for _, tc := range []struct{ name, payload, sort, scope string }{
		{"非法 JSON", `{`, Latest, Public},
		{"缺少 ID", `{"sort":"latest","scope":"public","time_ns":1}`, Latest, Public},
		{"ID 非正数", `{"sort":"latest","scope":"public","id":0,"time_ns":1}`, Latest, Public},
		{"ID 类型错误", `{"sort":"latest","scope":"public","id":"1","time_ns":1}`, Latest, Public},
		{"缺少时间", `{"sort":"latest","scope":"public","id":1}`, Latest, Public},
		{"缺少弹幕数", `{"sort":"danmaku","scope":"public","id":1}`, Danmaku, Public},
		{"缺少分数", `{"sort":"hot","scope":"public","id":1,"rank_score":null}`, Hot, Public},
		{"切换前的热门游标", `{"sort":"hot","scope":"public","id":1,"score":8.5}`, Hot, Public},
		{"多余排序值", `{"sort":"play","scope":"public","id":1,"count":3,"score":2}`, Play, Public},
		{"非有限分数", `{"sort":"hot","scope":"public","id":1,"rank_score":1e999}`, Hot, Public},
		{"非数值分数", `{"sort":"hot","scope":"public","id":1,"rank_score":"NaN"}`, Hot, Public},
		{"整数溢出", `{"sort":"play","scope":"public","id":1,"count":9223372036854775808}`, Play, Public},
		{"未知字段", `{"sort":"play","scope":"public","id":1,"count":3,"other":true}`, Play, Public},
		{"尾随数据", `{"sort":"play","scope":"public","id":1,"count":3}{}`, Play, Public},
		{"排序不符", `{"sort":"play","scope":"public","id":1,"count":3}`, Danmaku, Public},
		{"范围不符", `{"sort":"play","scope":"mine","id":1,"count":3}`, Play, Public},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := base64.RawURLEncoding.EncodeToString([]byte(tc.payload))
			if _, err := DecodeVideoCursor(token, tc.sort, tc.scope); !errors.Is(err, ErrInvalidVideoCursor) {
				t.Fatalf("非法游标返回 %v", err)
			}
		})
	}
	if _, err := DecodeVideoCursor("%%%illegal", Latest, Public); !errors.Is(err, ErrInvalidVideoCursor) {
		t.Fatalf("非法 Base64 返回 %v", err)
	}
	valid := base64.RawURLEncoding.EncodeToString([]byte(`{"sort":"latest","scope":"public","id":1,"time_ns":1}`))
	if _, err := DecodeVideoCursor(valid+"\n", Latest, Public); !errors.Is(err, ErrInvalidVideoCursor) {
		t.Fatalf("含换行符的游标返回 %v", err)
	}
}

func TestEncodeInvalidVideoCursor(t *testing.T) {
	for _, score := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := EncodeVideoCursor(VideoCursor{Sort: Hot, Scope: Public, ID: 1, Score: &score}); !errors.Is(err, ErrInvalidVideoCursor) {
			t.Fatalf("非法分数返回 %v", err)
		}
	}
}
