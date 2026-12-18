package main

import (
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed web/*
var webFS embed.FS

const (
	maxBody   = 10 * 1024 * 1024
	onlineMS  = 45000
	roleAdmin = "admin"
)

type Member struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	TokenHash string `json:"token_hash"`
	LastSeen  int64  `json:"last_seen"`
	CreatedAt int64  `json:"created_at"`
}

type Room struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Topic     string `json:"topic"`
	CreatedAt int64  `json:"created_at"`
}

type FileMeta struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Mime      string `json:"mime"`
	Size      int64  `json:"size"`
	CreatedAt int64  `json:"created_at"`
}

type Message struct {
	ID        int64  `json:"id"`
	RoomID    int64  `json:"room_id"`
	MemberID  int64  `json:"member_id"`
	Body      string `json:"body"`
	ReplyID   int64  `json:"reply_id,omitempty"`
	FileID    int64  `json:"file_id,omitempty"`
	CreatedAt int64  `json:"created_at"`
	EditedAt  int64  `json:"edited_at,omitempty"`
}

type Reaction struct {
	MessageID int64  `json:"message_id"`
	MemberID  int64  `json:"member_id"`
	Emoji     string `json:"emoji"`
}

type ReadMark struct {
	MemberID int64 `json:"member_id"`
	RoomID   int64 `json:"room_id"`
	LastID   int64 `json:"last_id"`
}

type stateData struct {
	Members      []*Member   `json:"members"`
	Rooms        []*Room     `json:"rooms"`
	Files        []*FileMeta `json:"files"`
	Messages     []*Message  `json:"messages"`
	Reactions    []Reaction  `json:"reactions"`
	Reads        []ReadMark  `json:"reads"`
	NextMemberID int64       `json:"next_member_id"`
	NextRoomID   int64       `json:"next_room_id"`
	NextFileID   int64       `json:"next_file_id"`
	NextMessage  int64       `json:"next_message_id"`
}

type Store struct {
	mu   sync.Mutex
	dir  string
	path string
	data stateData
}

func nowMs() int64 {
	return time.Now().UnixMilli()
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newToken() string {
	raw := make([]byte, 24)
	rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func openStore(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0755); err != nil {
		return nil, err
	}
	store := &Store{dir: dir, path: filepath.Join(dir, "state.json")}
	raw, err := os.ReadFile(store.path)
	if err == nil {
		if err := json.Unmarshal(raw, &store.data); err != nil {
			return nil, fmt.Errorf("state rusak: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	d := &store.data
	if d.Members == nil {
		d.Members = []*Member{}
	}
	if d.Rooms == nil {
		d.Rooms = []*Room{}
	}
	if d.Files == nil {
		d.Files = []*FileMeta{}
	}
	if d.Messages == nil {
		d.Messages = []*Message{}
	}
	if d.Reactions == nil {
		d.Reactions = []Reaction{}
	}
	if d.Reads == nil {
		d.Reads = []ReadMark{}
	}
	for _, m := range d.Members {
		if m.ID >= d.NextMemberID {
			d.NextMemberID = m.ID + 1
		}
	}
	for _, r := range d.Rooms {
		if r.ID >= d.NextRoomID {
			d.NextRoomID = r.ID + 1
		}
	}
	for _, f := range d.Files {
		if f.ID >= d.NextFileID {
			d.NextFileID = f.ID + 1
		}
	}
	for _, m := range d.Messages {
		if m.ID >= d.NextMessage {
			d.NextMessage = m.ID + 1
		}
	}
	if d.NextMemberID == 0 {
		d.NextMemberID = 1
	}
	if d.NextRoomID == 0 {
		d.NextRoomID = 1
	}
	if d.NextFileID == 0 {
		d.NextFileID = 1
	}
	if d.NextMessage == 0 {
		d.NextMessage = 1
	}
	if len(d.Rooms) == 0 {
		d.Rooms = append(d.Rooms, &Room{ID: d.NextRoomID, Name: "umum", Topic: "Ruang utama", CreatedAt: nowMs()})
		d.NextRoomID++
		if err := store.saveLocked(); err != nil {
			return nil, err
		}
	}
	return store, nil
}

func (s *Store) saveLocked() error {
	raw, err := json.Marshal(s.data)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

type Presence struct {
	mu     sync.Mutex
	counts map[int64]int
}

func newPresence() *Presence {
	return &Presence{counts: map[int64]int{}}
}

func (p *Presence) inc(id int64) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.counts[id]++
	return p.counts[id]
}

func (p *Presence) dec(id int64) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.counts[id]--
	if p.counts[id] <= 0 {
		delete(p.counts, id)
		return 0
	}
	return p.counts[id]
}

func (p *Presence) online(id int64, lastSeen int64) bool {
	if nowMs()-lastSeen < onlineMS {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.counts[id] > 0
}

type busEvent struct {
	seq int64
	raw []byte
}

type Bus struct {
	mu     sync.Mutex
	seq    int64
	events []busEvent
	subs   map[chan []byte]struct{}
}

func newBus() *Bus {
	return &Bus{subs: map[chan []byte]struct{}{}}
}

func (b *Bus) publish(event map[string]any) {
	b.mu.Lock()
	b.seq++
	event["seq"] = b.seq
	raw, _ := json.Marshal(event)
	b.events = append(b.events, busEvent{seq: b.seq, raw: raw})
	if len(b.events) > 1000 {
		b.events = b.events[len(b.events)-1000:]
	}
	targets := make([]chan []byte, 0, len(b.subs))
	for ch := range b.subs {
		targets = append(targets, ch)
	}
	b.mu.Unlock()
	for _, ch := range targets {
		select {
		case ch <- raw:
		default:
		}
	}
}

func (b *Bus) attach(since int64) (chan []byte, [][]byte, int64) {
	ch := make(chan []byte, 512)
	b.mu.Lock()
	defer b.mu.Unlock()
	var replay [][]byte
	if since > 0 {
		if since > b.seq || (len(b.events) > 0 && since < b.events[0].seq-1) {
			raw, _ := json.Marshal(map[string]any{"type": "reset", "seq": b.seq})
			replay = append(replay, raw)
		} else {
			for _, event := range b.events {
				if event.seq > since {
					replay = append(replay, event.raw)
				}
			}
		}
	}
	b.subs[ch] = struct{}{}
	return ch, replay, b.seq
}

func (b *Bus) detach(ch chan []byte) {
	b.mu.Lock()
	delete(b.subs, ch)
	b.mu.Unlock()
}

func (b *Bus) currentSeq() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

type apiError struct {
	status int
	msg    string
}

func (e *apiError) Error() string {
	return e.msg
}

func fail(status int, msg string) error {
	return &apiError{status: status, msg: msg}
}

type Server struct {
	store    *Store
	bus      *Bus
	presence *Presence
	quiet    bool
}

func newServer(dir string) (*Server, error) {
	store, err := openStore(dir)
	if err != nil {
		return nil, err
	}
	return &Server{
		store:    store,
		bus:      newBus(),
		presence: newPresence(),
		quiet:    os.Getenv("MUSENG_QUIET") != "",
	}, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func readJSON(r *http.Request, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1024*1024))
	if err != nil {
		return fail(400, "Gagal membaca body")
	}
	if len(raw) == 0 {
		return fail(400, "JSON tidak valid")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fail(400, "JSON tidak valid")
	}
	return nil
}

func validName(value string, label string, max int) (string, error) {
	name := strings.TrimSpace(value)
	count := utf8.RuneCountInString(name)
	if count < 1 || count > max {
		return "", fail(400, fmt.Sprintf("%s harus 1-%d karakter", label, max))
	}
	return name, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		override := r.Header.Get("X-HTTP-Method-Override")
		if override == http.MethodPatch || override == http.MethodDelete {
			r.Method = override
		}
	}
	defer func() {
		if rec := recover(); rec != nil {
			writeError(w, 500, "Kesalahan server")
		}
	}()
	path := r.URL.Path
	if !strings.HasPrefix(path, "/api/") {
		if r.Method != http.MethodGet {
			writeError(w, 404, "Tidak ditemukan")
			return
		}
		s.serveStatic(w, r)
		return
	}
	query := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && path == "/api/info":
		s.store.mu.Lock()
		setup := len(s.store.data.Members) == 0
		s.store.mu.Unlock()
		writeJSON(w, 200, map[string]any{"name": "museng", "setup": setup, "version": "1.0.0"})
	case r.Method == http.MethodPost && path == "/api/setup":
		s.handleSetup(w, r)
	case r.Method == http.MethodGet && path == "/api/events":
		s.handleEvents(w, r, query)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/api/files/"):
		s.handleFile(w, r, path, query)
	default:
		if err := s.handleAuthed(w, r, path, query); err != nil {
			var apiErr *apiError
			if errors.As(err, &apiErr) {
				writeError(w, apiErr.status, apiErr.msg)
			} else {
				writeError(w, 500, "Kesalahan server")
			}
		}
	}
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	names := map[string]string{
		"/":                     "index.html",
		"/index.html":           "index.html",
		"/app.js":               "app.js",
		"/style.css":            "style.css",
		"/manifest.webmanifest": "manifest.webmanifest",
		"/sw.js":                "sw.js",
		"/icon-192.png":         "icon-192.png",
		"/icon-512.png":         "icon-512.png",
	}
	name, ok := names[r.URL.Path]
	if !ok {
		writeError(w, 404, "Tidak ditemukan")
		return
	}
	raw, err := webFS.ReadFile("web/" + name)
	if err != nil {
		writeError(w, 404, "Tidak ditemukan")
		return
	}
	contentType := mime.TypeByExtension(filepath.Ext(name))
	switch filepath.Ext(name) {
	case ".html":
		contentType = "text/html; charset=utf-8"
	case ".js":
		contentType = "text/javascript; charset=utf-8"
	case ".css":
		contentType = "text/css; charset=utf-8"
	case ".webmanifest":
		contentType = "application/manifest+json"
	case ".png":
		contentType = "image/png"
	}
	cache := "public, max-age=3600"
	if name == "index.html" || name == "sw.js" {
		cache = "no-cache"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(200)
	w.Write(raw)
}

func (s *Server) authLocked(r *http.Request, query url.Values, touch bool) (*Member, error) {
	token := ""
	header := r.Header.Get("Authorization")
	if strings.HasPrefix(header, "Bearer ") {
		token = strings.TrimSpace(header[7:])
	}
	if token == "" {
		token = query.Get("token")
	}
	if token == "" {
		return nil, fail(401, "Token diperlukan")
	}
	hashed := hashToken(token)
	for _, member := range s.store.data.Members {
		if member.TokenHash == hashed {
			if touch {
				stamp := nowMs()
				if stamp-member.LastSeen > 5000 {
					member.LastSeen = stamp
				}
			}
			return member, nil
		}
	}
	return nil, fail(401, "Token tidak valid")
}

func (s *Server) createMemberLocked(name string, role string) (*Member, string, error) {
	for _, existing := range s.store.data.Members {
		if strings.EqualFold(existing.Name, name) {
			return nil, "", fail(409, "Nama sudah dipakai")
		}
	}
	token := newToken()
	member := &Member{
		ID:        s.store.data.NextMemberID,
		Name:      name,
		Role:      role,
		TokenHash: hashToken(token),
		CreatedAt: nowMs(),
	}
	s.store.data.NextMemberID++
	s.store.data.Members = append(s.store.data.Members, member)
	return member, token, nil
}

func (s *Server) findMemberLocked(id int64) *Member {
	for _, member := range s.store.data.Members {
		if member.ID == id {
			return member
		}
	}
	return nil
}

func (s *Server) findRoomLocked(id int64) *Room {
	for _, room := range s.store.data.Rooms {
		if room.ID == id {
			return room
		}
	}
	return nil
}

func (s *Server) findFileLocked(id int64) *FileMeta {
	for _, file := range s.store.data.Files {
		if file.ID == id {
			return file
		}
	}
	return nil
}

func (s *Server) findMessageLocked(id int64) *Message {
	for _, message := range s.store.data.Messages {
		if message.ID == id {
			return message
		}
	}
	return nil
}

func (s *Server) memberJSONLocked(member *Member) map[string]any {
	return map[string]any{
		"id":        member.ID,
		"name":      member.Name,
		"role":      member.Role,
		"online":    s.presence.online(member.ID, member.LastSeen),
		"last_seen": member.LastSeen,
	}
}

func (s *Server) messageJSONLocked(message *Message) map[string]any {
	sender := "dihapus"
	if member := s.findMemberLocked(message.MemberID); member != nil {
		sender = member.Name
	}
	item := map[string]any{
		"id":         message.ID,
		"room_id":    message.RoomID,
		"member_id":  message.MemberID,
		"sender":     sender,
		"body":       message.Body,
		"created_at": message.CreatedAt,
		"reactions":  map[string][]int64{},
	}
	if message.ReplyID != 0 {
		item["reply_id"] = message.ReplyID
	}
	if message.EditedAt != 0 {
		item["edited_at"] = message.EditedAt
	}
	if message.FileID != 0 {
		if file := s.findFileLocked(message.FileID); file != nil {
			item["file"] = map[string]any{"id": file.ID, "name": file.Name, "mime": file.Mime, "size": file.Size}
		}
	}
	reactions := map[string][]int64{}
	for _, reaction := range s.store.data.Reactions {
		if reaction.MessageID == message.ID {
			reactions[reaction.Emoji] = append(reactions[reaction.Emoji], reaction.MemberID)
		}
	}
	for emoji := range reactions {
		ids := reactions[emoji]
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	}
	item["reactions"] = reactions
	return item
}

func (s *Server) setReadLocked(memberID int64, roomID int64, lastID int64) {
	for i := range s.store.data.Reads {
		read := &s.store.data.Reads[i]
		if read.MemberID == memberID && read.RoomID == roomID {
			if lastID > read.LastID {
				read.LastID = lastID
			}
			return
		}
	}
	s.store.data.Reads = append(s.store.data.Reads, ReadMark{MemberID: memberID, RoomID: roomID, LastID: lastID})
}

func (s *Server) readLastLocked(memberID int64, roomID int64) int64 {
	for _, read := range s.store.data.Reads {
		if read.MemberID == memberID && read.RoomID == roomID {
			return read.LastID
		}
	}
	return 0
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	s.store.mu.Lock()
	if len(s.store.data.Members) > 0 {
		s.store.mu.Unlock()
		writeError(w, 409, "Server sudah disiapkan")
		return
	}
	name, err := validName(body.Name, "Nama", 40)
	if err != nil {
		s.store.mu.Unlock()
		writeError(w, 400, err.Error())
		return
	}
	member, token, err := s.createMemberLocked(name, roleAdmin)
	if err != nil {
		s.store.mu.Unlock()
		writeError(w, 400, err.Error())
		return
	}
	saveErr := s.store.saveLocked()
	s.store.mu.Unlock()
	if saveErr != nil {
		writeError(w, 500, "Gagal menyimpan state")
		return
	}
	s.bus.publish(map[string]any{"type": "members"})
	writeJSON(w, 201, map[string]any{
		"token":  token,
		"member": map[string]any{"id": member.ID, "name": member.Name, "role": member.Role},
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, query url.Values) {
	s.store.mu.Lock()
	member, err := s.authLocked(r, query, false)
	s.store.mu.Unlock()
	if err != nil {
		writeError(w, 401, err.Error())
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, 500, "Streaming tidak didukung")
		return
	}
	since, _ := strconv.ParseInt(query.Get("since"), 10, 64)
	ch, replay, seq := s.bus.attach(since)
	s.presence.inc(member.ID)
	stamp := nowMs()
	s.bus.publish(map[string]any{"type": "presence", "member_id": member.ID, "online": true, "last_seen": stamp})
	defer func() {
		s.bus.detach(ch)
		count := s.presence.dec(member.ID)
		left := nowMs()
		s.store.mu.Lock()
		if m := s.findMemberLocked(member.ID); m != nil {
			m.LastSeen = left
		}
		s.store.saveLocked()
		s.store.mu.Unlock()
		s.bus.publish(map[string]any{"type": "presence", "member_id": member.ID, "online": count > 0, "last_seen": left})
	}()
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	writeSSE := func(raw []byte) bool {
		if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	hello, _ := json.Marshal(map[string]any{"type": "hello", "seq": seq, "member_id": member.ID})
	if !writeSSE(hello) {
		return
	}
	for _, raw := range replay {
		if !writeSSE(raw) {
			return
		}
	}
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case raw := <-ch:
			if !writeSSE(raw) {
				return
			}
		case <-ticker.C:
			if !writeSSE([]byte(`{"type":"ping"}`)) {
				return
			}
		}
	}
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request, path string, query url.Values) {
	id, err := strconv.ParseInt(strings.TrimPrefix(path, "/api/files/"), 10, 64)
	if err != nil || id <= 0 || strings.Contains(strings.TrimPrefix(path, "/api/files/"), "/") {
		writeError(w, 404, "File tidak ditemukan")
		return
	}
	s.store.mu.Lock()
	if _, err := s.authLocked(r, query, true); err != nil {
		s.store.mu.Unlock()
		writeError(w, 401, err.Error())
		return
	}
	meta := s.findFileLocked(id)
	var copyMeta FileMeta
	if meta != nil {
		copyMeta = *meta
	}
	s.store.mu.Unlock()
	if meta == nil {
		writeError(w, 404, "File tidak ditemukan")
		return
	}
	file, err := os.Open(filepath.Join(s.store.dir, "files", strconv.FormatInt(id, 10)))
	if err != nil {
		writeError(w, 404, "File tidak ditemukan")
		return
	}
	defer file.Close()
	disposition := "attachment"
	if strings.HasPrefix(copyMeta.Mime, "image/") || strings.HasPrefix(copyMeta.Mime, "audio/") || strings.HasPrefix(copyMeta.Mime, "video/") || copyMeta.Mime == "application/pdf" {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", copyMeta.Mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename*=UTF-8''%s", disposition, url.PathEscape(copyMeta.Name)))
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if info, err := file.Stat(); err == nil {
		http.ServeContent(w, r, copyMeta.Name, info.ModTime(), file)
		return
	}
	writeError(w, 404, "File tidak ditemukan")
}

func (s *Server) handleAuthed(w http.ResponseWriter, r *http.Request, path string, query url.Values) error {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	member, err := s.authLocked(r, query, true)
	if err != nil {
		return err
	}
	if r.Method == http.MethodGet && path == "/api/state" {
		return s.apiStateLocked(w, member)
	}
	if r.Method == http.MethodGet && path == "/api/members" {
		rows := append([]*Member{}, s.store.data.Members...)
		sort.Slice(rows, func(i, j int) bool { return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name) })
		list := make([]map[string]any, 0, len(rows))
		for _, item := range rows {
			list = append(list, s.memberJSONLocked(item))
		}
		writeJSON(w, 200, map[string]any{"members": list})
		return nil
	}
	if r.Method == http.MethodGet {
		if id, ok := pathID(path, "/api/rooms/", "/messages"); ok {
			return s.apiMessagesLocked(w, r, member, id, query)
		}
	}
	if r.Method == http.MethodPatch {
		if id, ok := pathID(path, "/api/members/", ""); ok {
			return s.apiPatchMemberLocked(w, r, member, id)
		}
		if id, ok := pathID(path, "/api/rooms/", ""); ok {
			return s.apiPatchRoomLocked(w, r, member, id)
		}
		if id, ok := pathID(path, "/api/messages/", ""); ok {
			return s.apiEditMessageLocked(w, r, member, id)
		}
	}
	if r.Method == http.MethodDelete {
		if id, ok := pathID(path, "/api/rooms/", ""); ok {
			return s.apiDeleteRoomLocked(w, member, id)
		}
		if id, ok := pathID(path, "/api/messages/", ""); ok {
			return s.apiDeleteMessageLocked(w, member, id)
		}
	}
	if r.Method == http.MethodPost {
		switch path {
		case "/api/members":
			return s.apiCreateMemberLocked(w, r, member)
		case "/api/rooms":
			return s.apiCreateRoomLocked(w, r, member)
		case "/api/reads":
			return s.apiReadLocked(w, r, member)
		case "/api/files":
			return s.apiUploadLocked(w, r, member, query)
		case "/api/ping":
			writeJSON(w, 200, map[string]any{"ok": true})
			return nil
		}
		if id, ok := pathID(path, "/api/members/", "/token"); ok {
			return s.apiResetTokenLocked(w, member, id)
		}
		if id, ok := pathID(path, "/api/rooms/", "/messages"); ok {
			return s.apiPostMessageLocked(w, r, member, id)
		}
		if id, ok := pathID(path, "/api/messages/", "/reactions"); ok {
			return s.apiToggleReactionLocked(w, r, member, id)
		}
	}
	return fail(404, "Endpoint tidak ditemukan")
}

func pathID(path string, prefix string, suffix string) (int64, bool) {
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return 0, false
	}
	mid := path[len(prefix) : len(path)-len(suffix)]
	if mid == "" || strings.Contains(mid, "/") {
		return 0, false
	}
	id, err := strconv.ParseInt(mid, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (s *Server) requireAdmin(member *Member) error {
	if member.Role != roleAdmin {
		return fail(403, "Hanya admin")
	}
	return nil
}

func (s *Server) apiStateLocked(w http.ResponseWriter, member *Member) error {
	rooms := append([]*Room{}, s.store.data.Rooms...)
	sort.Slice(rooms, func(i, j int) bool { return strings.ToLower(rooms[i].Name) < strings.ToLower(rooms[j].Name) })
	roomList := make([]map[string]any, 0, len(rooms))
	for _, room := range rooms {
		unread := 0
		lastID := int64(0)
		readLast := s.readLastLocked(member.ID, room.ID)
		for _, message := range s.store.data.Messages {
			if message.RoomID != room.ID {
				continue
			}
			if message.ID > lastID {
				lastID = message.ID
			}
			if message.MemberID != member.ID && message.ID > readLast {
				unread++
			}
		}
		roomList = append(roomList, map[string]any{
			"id": room.ID, "name": room.Name, "topic": room.Topic, "unread": unread, "last_id": lastID,
		})
	}
	members := append([]*Member{}, s.store.data.Members...)
	sort.Slice(members, func(i, j int) bool { return strings.ToLower(members[i].Name) < strings.ToLower(members[j].Name) })
	memberList := make([]map[string]any, 0, len(members))
	for _, item := range members {
		memberList = append(memberList, s.memberJSONLocked(item))
	}
	writeJSON(w, 200, map[string]any{
		"me":      map[string]any{"id": member.ID, "name": member.Name, "role": member.Role},
		"rooms":   roomList,
		"members": memberList,
		"seq":     s.bus.currentSeq(),
	})
	return nil
}

func (s *Server) apiCreateMemberLocked(w http.ResponseWriter, r *http.Request, member *Member) error {
	if err := s.requireAdmin(member); err != nil {
		return err
	}
	var body struct {
		Name string `json:"name"`
		Role string `json:"role"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	name, err := validName(body.Name, "Nama", 40)
	if err != nil {
		return err
	}
	role := "member"
	if body.Role == roleAdmin {
		role = roleAdmin
	}
	created, token, err := s.createMemberLocked(name, role)
	if err != nil {
		return err
	}
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	writeJSON(w, 201, map[string]any{
		"token":  token,
		"member": map[string]any{"id": created.ID, "name": created.Name, "role": created.Role},
	})
	s.bus.publish(map[string]any{"type": "members"})
	return nil
}

func (s *Server) apiResetTokenLocked(w http.ResponseWriter, member *Member, id int64) error {
	if err := s.requireAdmin(member); err != nil {
		return err
	}
	target := s.findMemberLocked(id)
	if target == nil {
		return fail(404, "Anggota tidak ditemukan")
	}
	token := newToken()
	target.TokenHash = hashToken(token)
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	writeJSON(w, 200, map[string]any{"token": token})
	return nil
}

func (s *Server) apiPatchMemberLocked(w http.ResponseWriter, r *http.Request, member *Member, id int64) error {
	if err := s.requireAdmin(member); err != nil {
		return err
	}
	var body struct {
		Role string `json:"role"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	target := s.findMemberLocked(id)
	if target == nil {
		return fail(404, "Anggota tidak ditemukan")
	}
	role := "member"
	if body.Role == roleAdmin {
		role = roleAdmin
	}
	if target.Role == roleAdmin && role != roleAdmin {
		admins := 0
		for _, item := range s.store.data.Members {
			if item.Role == roleAdmin {
				admins++
			}
		}
		if admins <= 1 {
			return fail(400, "Admin terakhir tidak bisa diturunkan")
		}
	}
	target.Role = role
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
	s.bus.publish(map[string]any{"type": "members"})
	return nil
}

func (s *Server) apiCreateRoomLocked(w http.ResponseWriter, r *http.Request, member *Member) error {
	var body struct {
		Name  string `json:"name"`
		Topic string `json:"topic"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	name, err := validName(body.Name, "Nama ruang", 40)
	if err != nil {
		return err
	}
	topic := []rune(strings.TrimSpace(body.Topic))
	if len(topic) > 160 {
		topic = topic[:160]
	}
	for _, room := range s.store.data.Rooms {
		if strings.EqualFold(room.Name, name) {
			return fail(409, "Nama ruang sudah dipakai")
		}
	}
	room := &Room{ID: s.store.data.NextRoomID, Name: name, Topic: string(topic), CreatedAt: nowMs()}
	s.store.data.NextRoomID++
	s.store.data.Rooms = append(s.store.data.Rooms, room)
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	writeJSON(w, 201, map[string]any{"room": map[string]any{
		"id": room.ID, "name": room.Name, "topic": room.Topic, "created_at": room.CreatedAt,
	}})
	s.bus.publish(map[string]any{"type": "rooms"})
	return nil
}

func (s *Server) apiPatchRoomLocked(w http.ResponseWriter, r *http.Request, member *Member, id int64) error {
	if err := s.requireAdmin(member); err != nil {
		return err
	}
	var body struct {
		Name  *string `json:"name"`
		Topic *string `json:"topic"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	room := s.findRoomLocked(id)
	if room == nil {
		return fail(404, "Ruang tidak ditemukan")
	}
	name := room.Name
	if body.Name != nil {
		name = *body.Name
	}
	validated, err := validName(name, "Nama ruang", 40)
	if err != nil {
		return err
	}
	topic := room.Topic
	if body.Topic != nil {
		runes := []rune(strings.TrimSpace(*body.Topic))
		if len(runes) > 160 {
			runes = runes[:160]
		}
		topic = string(runes)
	}
	for _, other := range s.store.data.Rooms {
		if other.ID != id && strings.EqualFold(other.Name, validated) {
			return fail(409, "Nama ruang sudah dipakai")
		}
	}
	room.Name = validated
	room.Topic = topic
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	writeJSON(w, 200, map[string]any{"room": map[string]any{"id": room.ID, "name": room.Name, "topic": room.Topic}})
	s.bus.publish(map[string]any{"type": "rooms"})
	return nil
}

func (s *Server) apiDeleteRoomLocked(w http.ResponseWriter, member *Member, id int64) error {
	if err := s.requireAdmin(member); err != nil {
		return err
	}
	if len(s.store.data.Rooms) <= 1 {
		return fail(400, "Ruang terakhir tidak bisa dihapus")
	}
	if s.findRoomLocked(id) == nil {
		return fail(404, "Ruang tidak ditemukan")
	}
	rooms := make([]*Room, 0, len(s.store.data.Rooms)-1)
	for _, room := range s.store.data.Rooms {
		if room.ID != id {
			rooms = append(rooms, room)
		}
	}
	s.store.data.Rooms = rooms
	removedMessages := map[int64]bool{}
	keptMessages := make([]*Message, 0, len(s.store.data.Messages))
	for _, message := range s.store.data.Messages {
		if message.RoomID == id {
			removedMessages[message.ID] = true
		} else {
			keptMessages = append(keptMessages, message)
		}
	}
	s.store.data.Messages = keptMessages
	keptReactions := make([]Reaction, 0, len(s.store.data.Reactions))
	for _, reaction := range s.store.data.Reactions {
		if !removedMessages[reaction.MessageID] {
			keptReactions = append(keptReactions, reaction)
		}
	}
	s.store.data.Reactions = keptReactions
	keptReads := make([]ReadMark, 0, len(s.store.data.Reads))
	for _, read := range s.store.data.Reads {
		if read.RoomID != id {
			keptReads = append(keptReads, read)
		}
	}
	s.store.data.Reads = keptReads
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
	s.bus.publish(map[string]any{"type": "rooms", "deleted_room": id})
	return nil
}

func (s *Server) apiMessagesLocked(w http.ResponseWriter, r *http.Request, member *Member, roomID int64, query url.Values) error {
	if s.findRoomLocked(roomID) == nil {
		return fail(404, "Ruang tidak ditemukan")
	}
	after, _ := strconv.ParseInt(query.Get("after"), 10, 64)
	before, _ := strconv.ParseInt(query.Get("before"), 10, 64)
	limit := 100
	if parsed, err := strconv.Atoi(query.Get("limit")); err == nil && parsed > 0 {
		limit = parsed
	}
	if limit > 200 {
		limit = 200
	}
	q := strings.ToLower(strings.TrimSpace(query.Get("q")))
	if len([]rune(q)) > 100 {
		q = string([]rune(q)[:100])
	}
	matched := make([]*Message, 0)
	for _, message := range s.store.data.Messages {
		if message.RoomID != roomID {
			continue
		}
		if after > 0 && message.ID <= after {
			continue
		}
		if before > 0 && message.ID >= before {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(message.Body), q) {
			continue
		}
		matched = append(matched, message)
	}
	if after > 0 {
		if len(matched) > limit {
			matched = matched[:limit]
		}
	} else if len(matched) > limit {
		matched = matched[len(matched)-limit:]
	}
	list := make([]map[string]any, 0, len(matched))
	for _, message := range matched {
		list = append(list, s.messageJSONLocked(message))
	}
	writeJSON(w, 200, map[string]any{"messages": list})
	return nil
}

func (s *Server) apiPostMessageLocked(w http.ResponseWriter, r *http.Request, member *Member, roomID int64) error {
	if s.findRoomLocked(roomID) == nil {
		return fail(404, "Ruang tidak ditemukan")
	}
	var body struct {
		Body    string `json:"body"`
		ReplyID int64  `json:"reply_id"`
		FileID  int64  `json:"file_id"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	text := strings.TrimSpace(body.Body)
	if utf8.RuneCountInString(text) > 8000 {
		return fail(400, "Pesan maksimal 8000 karakter")
	}
	if body.ReplyID != 0 {
		reply := s.findMessageLocked(body.ReplyID)
		if reply == nil || reply.RoomID != roomID {
			return fail(400, "Balasan tidak valid")
		}
	}
	if body.FileID != 0 && s.findFileLocked(body.FileID) == nil {
		return fail(400, "File tidak valid")
	}
	if text == "" && body.FileID == 0 {
		return fail(400, "Pesan kosong")
	}
	message := &Message{
		ID:        s.store.data.NextMessage,
		RoomID:    roomID,
		MemberID:  member.ID,
		Body:      text,
		ReplyID:   body.ReplyID,
		FileID:    body.FileID,
		CreatedAt: nowMs(),
	}
	s.store.data.NextMessage++
	s.store.data.Messages = append(s.store.data.Messages, message)
	s.setReadLocked(member.ID, roomID, message.ID)
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	item := s.messageJSONLocked(message)
	writeJSON(w, 201, map[string]any{"message": item})
	s.bus.publish(map[string]any{"type": "message", "message": item})
	return nil
}

func (s *Server) apiEditMessageLocked(w http.ResponseWriter, r *http.Request, member *Member, id int64) error {
	message := s.findMessageLocked(id)
	if message == nil {
		return fail(404, "Pesan tidak ditemukan")
	}
	if message.MemberID != member.ID && member.Role != roleAdmin {
		return fail(403, "Tidak boleh mengubah pesan ini")
	}
	var body struct {
		Body string `json:"body"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	text := strings.TrimSpace(body.Body)
	count := utf8.RuneCountInString(text)
	if count < 1 || count > 8000 {
		return fail(400, "Pesan harus 1-8000 karakter")
	}
	message.Body = text
	message.EditedAt = nowMs()
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	item := s.messageJSONLocked(message)
	writeJSON(w, 200, map[string]any{"message": item})
	s.bus.publish(map[string]any{"type": "message", "message": item})
	return nil
}

func (s *Server) apiDeleteMessageLocked(w http.ResponseWriter, member *Member, id int64) error {
	message := s.findMessageLocked(id)
	if message == nil {
		return fail(404, "Pesan tidak ditemukan")
	}
	if message.MemberID != member.ID && member.Role != roleAdmin {
		return fail(403, "Tidak boleh menghapus pesan ini")
	}
	roomID := message.RoomID
	messages := make([]*Message, 0, len(s.store.data.Messages)-1)
	for _, item := range s.store.data.Messages {
		if item.ID == id {
			continue
		}
		if item.ReplyID == id {
			item.ReplyID = 0
		}
		messages = append(messages, item)
	}
	s.store.data.Messages = messages
	reactions := make([]Reaction, 0, len(s.store.data.Reactions))
	for _, reaction := range s.store.data.Reactions {
		if reaction.MessageID != id {
			reactions = append(reactions, reaction)
		}
	}
	s.store.data.Reactions = reactions
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
	s.bus.publish(map[string]any{"type": "message_delete", "id": id, "room_id": roomID})
	return nil
}

func (s *Server) apiToggleReactionLocked(w http.ResponseWriter, r *http.Request, member *Member, id int64) error {
	message := s.findMessageLocked(id)
	if message == nil {
		return fail(404, "Pesan tidak ditemukan")
	}
	var body struct {
		Emoji string `json:"emoji"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	emoji := strings.TrimSpace(body.Emoji)
	count := utf8.RuneCountInString(emoji)
	if count < 1 || count > 16 {
		return fail(400, "Emoji tidak valid")
	}
	found := -1
	for i, reaction := range s.store.data.Reactions {
		if reaction.MessageID == id && reaction.MemberID == member.ID && reaction.Emoji == emoji {
			found = i
			break
		}
	}
	if found >= 0 {
		s.store.data.Reactions = append(s.store.data.Reactions[:found], s.store.data.Reactions[found+1:]...)
	} else {
		s.store.data.Reactions = append(s.store.data.Reactions, Reaction{MessageID: id, MemberID: member.ID, Emoji: emoji})
	}
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	item := s.messageJSONLocked(message)
	writeJSON(w, 200, map[string]any{"message": item})
	s.bus.publish(map[string]any{"type": "message", "message": item})
	return nil
}

func (s *Server) apiReadLocked(w http.ResponseWriter, r *http.Request, member *Member) error {
	var body struct {
		RoomID int64 `json:"room_id"`
		LastID int64 `json:"last_id"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if s.findRoomLocked(body.RoomID) == nil {
		return fail(404, "Ruang tidak ditemukan")
	}
	s.setReadLocked(member.ID, body.RoomID, body.LastID)
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
	s.bus.publish(map[string]any{"type": "read", "member_id": member.ID, "room_id": body.RoomID, "last_id": body.LastID})
	return nil
}

var validMime = regexp.MustCompile(`^[a-zA-Z0-9.+-]+/[a-zA-Z0-9.+-]+$`)

func (s *Server) apiUploadLocked(w http.ResponseWriter, r *http.Request, member *Member, query url.Values) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return fail(400, "Gagal membaca file")
	}
	if len(raw) == 0 {
		return fail(400, "File kosong")
	}
	if len(raw) > maxBody {
		return fail(413, "Payload terlalu besar")
	}
	nameRaw := query.Get("name")
	if nameRaw == "" {
		nameRaw = "file"
	}
	name, err := validName(nameRaw, "Nama file", 180)
	if err != nil {
		return fail(400, "Nama file tidak valid")
	}
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	mimeType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])
	if !validMime.MatchString(mimeType) {
		mimeType = "application/octet-stream"
	}
	id := s.store.data.NextFileID
	path := filepath.Join(s.store.dir, "files", strconv.FormatInt(id, 10))
	if err := os.WriteFile(path, raw, 0644); err != nil {
		return fail(500, "Gagal menyimpan file")
	}
	s.store.data.NextFileID++
	meta := &FileMeta{ID: id, Name: clean, Mime: mimeType, Size: int64(len(raw)), CreatedAt: nowMs()}
	s.store.data.Files = append(s.store.data.Files, meta)
	if err := s.store.saveLocked(); err != nil {
		return fail(500, "Gagal menyimpan state")
	}
	writeJSON(w, 201, map[string]any{"file": map[string]any{
		"id": meta.ID, "name": meta.Name, "mime": meta.Mime, "size": meta.Size,
	}})
	s.bus.publish(map[string]any{"type": "files"})
	return nil
}
