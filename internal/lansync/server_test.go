package lansync

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"qinshu/internal/config"
	"qinshu/internal/dict"
)

func signedRequest(t *testing.T, method, url, pin string, payload any) *http.Response {
	t.Helper()
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
	}
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("X-QinShu-Ts", ts)
	req.Header.Set("X-QinShu-Sig", SignPayload(pin, ts, body))
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	return resp
}

func TestStarTopologyMultiPhoneIncrementalSync(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("alloc free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cfg := config.Default()
	cfg.LanSyncEnabled = true
	cfg.LanSyncPort = port
	cfg.LanSyncPin = "839204"

	d := dict.NewWithUserDir(dir, dir)
	t.Cleanup(d.Close)
	d.BoostWordBy("pinyin", "ceshi", "测试", 1500)
	d.BoostWordBy("wubi", "a", "工", 2000) // 五笔不应被发给安卓也不应被覆盖

	srv, err := Start(cfg, d, dir)
	if err != nil {
		t.Fatalf("start lansync server: %v", err)
	}
	defer srv.Close()

	baseURL := "http://" + srv.Addr()

	// 1. 手机 A 首次预检：应提示有增量
	resp := signedRequest(t, http.MethodGet, baseURL+"/api/sync/peek?device_id=phone-a&client_seq=1&client_pulled_seq=0", cfg.LanSyncPin, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("peek status = %d", resp.StatusCode)
	}
	var peek PeekResponse
	if err := json.NewDecoder(resp.Body).Decode(&peek); err != nil {
		t.Fatalf("decode peek: %v", err)
	}
	if !peek.HasDelta {
		t.Fatalf("expected has_delta=true on initial peek")
	}

	// 2. 手机 A 上传自己的新词「飞牛」并拉取桌面快照
	nowMs := time.Now().UnixMilli()
	reqA := DeltaRequest{
		DeviceID:        "phone-a",
		DeviceName:      "Pixel-A",
		ClientSeq:       1,
		ClientPulledSeq: 0,
		Ops: []dict.DeltaOp{
			{Kind: "freq", Source: "pinyin", Code: "feiniu", Word: "飞牛", Bonus: 2500, UpdatedAtMs: nowMs},
			{Kind: "phrase", Code: "fn", Word: "飞牛NAS", UpdatedAtMs: nowMs},
		},
	}
	respA := signedRequest(t, http.MethodPost, baseURL+"/api/sync/delta", cfg.LanSyncPin, reqA)
	defer respA.Body.Close()
	var deltaA DeltaResponse
	if err := json.NewDecoder(respA.Body).Decode(&deltaA); err != nil {
		t.Fatalf("decode deltaA: %v", err)
	}
	if !deltaA.FullSnapshot || deltaA.AppliedFromPeer != 2 {
		t.Fatalf("unexpected deltaA: %+v", deltaA)
	}
	for _, op := range deltaA.Ops {
		if op.Source == "wubi" {
			t.Fatalf("wubi entry should not be sent to Android: %+v", op)
		}
	}

	// 3. 手机 A 再次预检（无新词）：HasDelta 必须为 false
	peekURL2 := fmt.Sprintf("%s/api/sync/peek?device_id=phone-a&client_seq=1&client_pulled_seq=%d", baseURL, deltaA.ServerSeq)
	respA2 := signedRequest(t, http.MethodGet, peekURL2, cfg.LanSyncPin, nil)
	defer respA2.Body.Close()
	var peek2 PeekResponse
	_ = json.NewDecoder(respA2.Body).Decode(&peek2)
	if peek2.HasDelta {
		t.Fatalf("expected has_delta=false when no new words, got %+v", peek2)
	}

	// 4. 手机 B 首次同步：应自动汇聚电脑原词 + 手机 A 刚上传的「飞牛」与短语
	reqB := DeltaRequest{
		DeviceID:        "phone-b",
		DeviceName:      "Xiaomi-B",
		ClientSeq:       0,
		ClientPulledSeq: 0,
	}
	respB := signedRequest(t, http.MethodPost, baseURL+"/api/sync/delta", cfg.LanSyncPin, reqB)
	defer respB.Body.Close()
	var deltaB DeltaResponse
	_ = json.NewDecoder(respB.Body).Decode(&deltaB)

	foundFeiniu := false
	foundPhrase := false
	for _, op := range deltaB.Ops {
		if op.Kind == "freq" && op.Word == "飞牛" && op.Bonus == 2500 {
			foundFeiniu = true
		}
		if op.Kind == "phrase" && op.Code == "fn" && op.Word == "飞牛NAS" {
			foundPhrase = true
		}
	}
	if !foundFeiniu || !foundPhrase {
		t.Fatalf("phone-b should receive phone-a's synced word & phrase, ops=%+v", deltaB.Ops)
	}

	// 5. 桌面端五笔词频应完好保留
	if got := d.GetUserBonus("wubi", "a", "工"); got != 2000 {
		t.Fatalf("wubi bonus altered: got %d want 2000", got)
	}
}
