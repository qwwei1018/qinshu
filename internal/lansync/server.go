package lansync

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"qinshu/internal/config"
	"qinshu/internal/dict"
)

const (
	DefaultHTTPPort     = 47891
	DefaultDiscoverPort = 47890
	DiscoverMagicPrefix = "QINSHU_DISCOVER:"
	maxBodyBytes        = 4 << 20 // 4 MiB 安全上限
	maxClockSkewSec     = 180     // 允许双端时钟偏差 ±3 分钟
)

// PeerState 记录每台安卓端（支持一电脑多手机）的独立同步水位线。
type PeerState struct {
	DeviceID       string `json:"device_id"`
	DeviceName     string `json:"device_name"`
	LastPulledSeq  int64  `json:"last_pulled_seq"` // 电脑已从该手机拉取到的最大 rev
	LastPushedSeq  int64  `json:"last_pushed_seq"` // 该手机已从电脑拉取到的最大 server_seq
	LastSyncUnixMs int64  `json:"last_sync_unix_ms"`
}

type peerStoreData struct {
	ServerID string                `json:"server_id"`
	Peers    map[string]*PeerState `json:"peers"`
}

// PeekResponse 为轻量预检响应（约 120 字节），手机端据此判断今天是否有增量。
type PeekResponse struct {
	OK              bool   `json:"ok"`
	ServerID        string `json:"server_id"`
	ServerName      string `json:"server_name"`
	ServerSeq       int64  `json:"server_seq"`
	ServerPulledSeq int64  `json:"server_pulled_seq"`
	HasDelta        bool   `json:"has_delta"`
}

// DeltaRequest 为手机端发起的一次性双向增量交换请求。
type DeltaRequest struct {
	DeviceID        string         `json:"device_id"`
	DeviceName      string         `json:"device_name"`
	ClientSeq       int64          `json:"client_seq"`
	ClientPulledSeq int64          `json:"client_pulled_seq"` // 手机上次从本机拉到的 server_seq（0 表示首次配对）
	Ops             []dict.DeltaOp `json:"ops"`
}

// DeltaResponse 为电脑端返回的增量响应。
type DeltaResponse struct {
	OK              bool           `json:"ok"`
	ServerID        string         `json:"server_id"`
	ServerName      string         `json:"server_name"`
	ServerSeq       int64          `json:"server_seq"`
	ServerPulledSeq int64          `json:"server_pulled_seq"`
	AppliedFromPeer int            `json:"applied_from_peer"`
	FullSnapshot    bool           `json:"full_snapshot"`
	Ops             []dict.DeltaOp `json:"ops"`
}

// DiscoverReply 为 UDP 47890 单包被动应答载荷。
type DiscoverReply struct {
	App        string `json:"app"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	HTTPPort   int    `json:"http_port"`
	ServerSeq  int64  `json:"server_seq"`
}

// Server 实现 Win11 桌面端零轮询、被动响应的局域网增量同步服务。
// 不主动广播、不扫描局域网，空闲时 0% CPU 休眠等待手机端每日一次请求。
type Server struct {
	cfg         *config.Config
	dict        *dict.Dictionary
	userDataDir string
	peerPath    string
	httpPort    int
	udpPort     int

	mu         sync.Mutex
	serverID   string
	serverName string
	peers      map[string]*PeerState

	httpSrv  *http.Server
	httpLn   net.Listener
	udpConn  *net.UDPConn
	stopOnce sync.Once
	closedCh chan struct{}
}

// Start 启动局域网被动增量同步服务（TCP HTTP + UDP 单包被动应答）。
func Start(cfg *config.Config, d *dict.Dictionary, userDataDir string) (*Server, error) {
	if cfg == nil || !cfg.LanSyncEnabled {
		return nil, nil
	}
	port := cfg.LanSyncPort
	if port <= 0 || port > 65535 {
		port = DefaultHTTPPort
	}
	host, _ := os.Hostname()
	if strings.TrimSpace(host) == "" {
		host = "Win11-QinShu"
	}

	s := &Server{
		cfg:         cfg,
		dict:        d,
		userDataDir: userDataDir,
		peerPath:    filepath.Join(userDataDir, "lan_sync_peers.json"),
		httpPort:    port,
		udpPort:     DefaultDiscoverPort,
		serverName:  host,
		peers:       make(map[string]*PeerState),
		closedCh:    make(chan struct{}),
	}
	s.loadPeers()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/sync/peek", s.handlePeek)
	mux.HandleFunc("/api/sync/delta", s.handleDelta)

	ln, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", s.httpPort))
	if err != nil {
		return nil, fmt.Errorf("监听局域网同步端口 %d 失败: %w", s.httpPort, err)
	}
	s.httpLn = ln
	s.httpPort = ln.Addr().(*net.TCPAddr).Port
	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
	}

	go func() {
		_ = s.httpSrv.Serve(ln)
	}()

	// UDP 发现端口为可选增强（端口被占时不影响缓存 IP / 手动 IP 直连 TCP）
	if udpAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("0.0.0.0:%d", s.udpPort)); err == nil {
		if conn, err := net.ListenUDP("udp4", udpAddr); err == nil {
			s.udpConn = conn
			go s.serveUDP(conn)
		}
	}

	return s, nil
}

// Addr 返回实际监听的 TCP 地址（便于单元测试或日志输出）。
func (s *Server) Addr() string {
	if s == nil || s.httpLn == nil {
		return ""
	}
	return s.httpLn.Addr().String()
}

// Close 优雅停止 HTTP 与 UDP 被动监听。
func (s *Server) Close() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.closedCh)
		if s.udpConn != nil {
			_ = s.udpConn.Close()
		}
		if s.httpSrv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = s.httpSrv.Shutdown(ctx)
		}
	})
}

func (s *Server) loadPeers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.peerPath)
	if err == nil {
		var data peerStoreData
		if json.Unmarshal(raw, &data) == nil {
			s.serverID = data.ServerID
			if data.Peers != nil {
				s.peers = data.Peers
			}
		}
	}
	if strings.TrimSpace(s.serverID) == "" {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s-%d", s.serverName, time.Now().UnixNano())))
		s.serverID = "win-" + hex.EncodeToString(sum[:6])
		s.savePeersLocked()
	}
}

func (s *Server) savePeersLocked() {
	data := peerStoreData{
		ServerID: s.serverID,
		Peers:    s.peers,
	}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(s.userDataDir, 0o755)
	tmp := s.peerPath + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		_ = os.Rename(tmp, s.peerPath)
	}
}

func (s *Server) pin() string {
	if s.cfg == nil {
		return ""
	}
	return strings.TrimSpace(s.cfg.LanSyncPin)
}

// GroupHash 计算配对码分组摘要（前 16 位十六进制），UDP 探测不暴露明文配对码。
func GroupHash(pin string) string {
	sum := sha256.Sum256([]byte("qinshu-lan:" + strings.TrimSpace(pin)))
	return hex.EncodeToString(sum[:8])
}

// SignPayload 生成请求防篡改签名：HMAC-SHA256(pin, ts + "\n" + body)。
func SignPayload(pin, ts string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(strings.TrimSpace(pin)))
	mac.Write([]byte(ts))
	mac.Write([]byte("\n"))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) verifyRequest(r *http.Request, body []byte) bool {
	pin := s.pin()
	if pin == "" {
		return false
	}
	tsStr := strings.TrimSpace(r.Header.Get("X-QinShu-Ts"))
	sig := strings.TrimSpace(r.Header.Get("X-QinShu-Sig"))
	if tsStr == "" || sig == "" {
		return false
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return false
	}
	if math.Abs(float64(time.Now().Unix()-ts)) > maxClockSkewSec {
		return false
	}
	expected := SignPayload(pin, tsStr, body)
	return hmac.Equal([]byte(strings.ToLower(sig)), []byte(expected))
}

func (s *Server) serveUDP(conn *net.UDPConn) {
	buf := make([]byte, 512)
	for {
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-s.closedCh:
				return
			default:
				continue
			}
		}
		msg := strings.TrimSpace(string(buf[:n]))
		if !strings.HasPrefix(msg, DiscoverMagicPrefix) {
			continue
		}
		pin := s.pin()
		if pin == "" {
			continue
		}
		want := GroupHash(pin)
		got := strings.TrimPrefix(msg, DiscoverMagicPrefix)
		if !hmac.Equal([]byte(strings.ToLower(got)), []byte(want)) {
			continue
		}

		reply := DiscoverReply{
			App:        "qinshu-ime",
			ServerID:   s.serverID,
			ServerName: s.serverName,
			HTTPPort:   s.httpPort,
			ServerSeq:  s.dict.SyncSeq(),
		}
		raw, err := json.Marshal(reply)
		if err == nil {
			_, _ = conn.WriteToUDP(raw, remote)
		}
	}
}

func (s *Server) handlePeek(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.verifyRequest(r, nil) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	q := r.URL.Query()
	deviceID := strings.TrimSpace(q.Get("device_id"))
	clientSeq, _ := strconv.ParseInt(q.Get("client_seq"), 10, 64)
	clientPulledSeq, _ := strconv.ParseInt(q.Get("client_pulled_seq"), 10, 64)

	serverSeq := s.dict.SyncSeq()

	s.mu.Lock()
	var serverPulled int64
	if deviceID != "" {
		if ps, ok := s.peers[deviceID]; ok {
			serverPulled = ps.LastPulledSeq
		}
	}
	s.mu.Unlock()

	// 任意一端有未同步增量（或首次握手 clientPulledSeq == 0 且本机有词）即判定 has_delta = true
	hasDelta := (serverSeq > clientPulledSeq) || (clientSeq > serverPulled)
	if clientPulledSeq == 0 && s.dict.HasSyncableData() {
		hasDelta = true
	}

	writeJSON(w, http.StatusOK, PeekResponse{
		OK:              true,
		ServerID:        s.serverID,
		ServerName:      s.serverName,
		ServerSeq:       serverSeq,
		ServerPulledSeq: serverPulled,
		HasDelta:        hasDelta,
	})
}

func (s *Server) handleDelta(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		http.Error(w, "read body error", http.StatusBadRequest)
		return
	}
	if !s.verifyRequest(r, body) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req DeltaRequest
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	req.DeviceID = strings.TrimSpace(req.DeviceID)
	if req.DeviceID == "" {
		http.Error(w, "missing device_id", http.StatusBadRequest)
		return
	}

	// 1. 先导出电脑端需要发给该手机的增量（避免把刚合并进来的手机自己的 ops 再弹回）
	var outgoing []dict.DeltaOp
	var fullSnap bool
	var outSeq int64

	if req.ClientPulledSeq <= 0 {
		outgoing, outSeq = s.dict.ExportFullSnapshot(true) // excludeWubi=true，避免下发无用五笔词条给安卓
		fullSnap = true
	} else {
		outgoing, outSeq = s.dict.ExportDelta(req.ClientPulledSeq, true)
	}

	// 2. 合并手机上传的增量词频与自定义短语（新产生的变更会写入桌面 oplog，供其他手机次日拉取）
	applied := 0
	if len(req.Ops) > 0 {
		applied = s.dict.MergeDelta(req.Ops)
		s.dict.FlushUserDict()
	}

	// 3. 记录该手机的独立水位线（若合并了新词，serverSeq 可能已前进，使用最新 seq 作为该手机已对齐点）
	latestSeq := s.dict.SyncSeq()
	if latestSeq > outSeq {
		outSeq = latestSeq
	}

	s.mu.Lock()
	ps := s.peers[req.DeviceID]
	if ps == nil {
		ps = &PeerState{DeviceID: req.DeviceID}
		s.peers[req.DeviceID] = ps
	}
	if strings.TrimSpace(req.DeviceName) != "" {
		ps.DeviceName = strings.TrimSpace(req.DeviceName)
	}
	if req.ClientSeq > ps.LastPulledSeq {
		ps.LastPulledSeq = req.ClientSeq
	}
	ps.LastPushedSeq = outSeq
	ps.LastSyncUnixMs = time.Now().UnixMilli()
	serverPulled := ps.LastPulledSeq
	s.savePeersLocked()
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, DeltaResponse{
		OK:              true,
		ServerID:        s.serverID,
		ServerName:      s.serverName,
		ServerSeq:       outSeq,
		ServerPulledSeq: serverPulled,
		AppliedFromPeer: applied,
		FullSnapshot:    fullSnap,
		Ops:             outgoing,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
