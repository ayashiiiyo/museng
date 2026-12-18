package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testEnv struct {
	t       *testing.T
	server  *httptest.Server
	srv     *Server
	admin   string
	adminID int64
	budi    string
	budiID  int64
}

func call(t *testing.T, method string, target string, token string, body any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequest(method, target, reader)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var data map[string]any
	_ = decoder.Decode(&data)
	return response.StatusCode, data
}

func num(value any) int64 {
	return asInt(value)
}

func setupEnv(t *testing.T) *testEnv {
	t.Helper()
	srv, err := newServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	env := &testEnv{t: t, server: ts, srv: srv}
	status, data := call(t, "POST", ts.URL+"/api/setup", "", map[string]any{"name": "Admin"})
	if status != 201 {
		t.Fatalf("setup status %d %v", status, data)
	}
	env.admin = asStr(data["token"])
	env.adminID = num(asMap(data["member"])["id"])
	status, data = call(t, "POST", ts.URL+"/api/members", env.admin, map[string]any{"name": "Budi", "role": "member"})
	if status != 201 {
		t.Fatalf("member status %d %v", status, data)
	}
	env.budi = asStr(data["token"])
	env.budiID = num(asMap(data["member"])["id"])
	return env
}

func TestSetupAndAuth(t *testing.T) {
	env := setupEnv(t)
	status, info := call(t, "GET", env.server.URL+"/api/info", "", nil)
	if status != 200 || info["setup"] != false {
		t.Fatalf("info %d %v", status, info)
	}
	status, _ = call(t, "POST", env.server.URL+"/api/setup", "", map[string]any{"name": "Lain"})
	if status != 409 {
		t.Fatalf("setup ulang harus 409, dapat %d", status)
	}
	if status, _ = call(t, "GET", env.server.URL+"/api/state", "", nil); status != 401 {
		t.Fatalf("tanpa token harus 401, dapat %d", status)
	}
	if status, _ = call(t, "GET", env.server.URL+"/api/state", "salah", nil); status != 401 {
		t.Fatalf("token salah harus 401, dapat %d", status)
	}
	status, state := call(t, "GET", env.server.URL+"/api/state", env.budi, nil)
	if status != 200 || asStr(asMap(state["me"])["name"]) != "Budi" {
		t.Fatalf("state %d %v", status, state)
	}
}

func TestMembersAndRooms(t *testing.T) {
	env := setupEnv(t)
	if status, _ := call(t, "POST", env.server.URL+"/api/members", env.budi, map[string]any{"name": "X"}); status != 403 {
		t.Fatalf("member biasa tidak boleh tambah anggota: %d", status)
	}
	status, data := call(t, "POST", env.server.URL+"/api/members", env.admin, map[string]any{"name": "Sari"})
	if status != 201 || len(asStr(data["token"])) < 20 {
		t.Fatalf("tambah sari %d %v", status, data)
	}
	sari := asStr(data["token"])
	if status, _ = call(t, "POST", env.server.URL+"/api/members", env.admin, map[string]any{"name": "sari"}); status != 409 {
		t.Fatalf("nama ganda harus 409: %d", status)
	}
	status, room := call(t, "POST", env.server.URL+"/api/rooms", env.budi, map[string]any{"name": "acak", "topic": "uji"})
	if status != 201 {
		t.Fatalf("buat ruang %d %v", status, room)
	}
	roomID := num(asMap(room["room"])["id"])
	if status, _ = call(t, "PATCH", fmt.Sprintf("%s/api/rooms/%d", env.server.URL, roomID), env.budi, map[string]any{"name": "x"}); status != 403 {
		t.Fatalf("member biasa tidak boleh ubah ruang: %d", status)
	}
	if status, _ = call(t, "PATCH", fmt.Sprintf("%s/api/rooms/%d", env.server.URL, roomID), env.admin, map[string]any{"name": "acak2", "topic": "ubah"}); status != 200 {
		t.Fatalf("admin ubah ruang: %d", status)
	}
	if status, _ = call(t, "DELETE", fmt.Sprintf("%s/api/rooms/%d", env.server.URL, roomID), env.admin, nil); status != 200 {
		t.Fatalf("hapus ruang: %d", status)
	}
	status, reset := call(t, "POST", fmt.Sprintf("%s/api/members/%d/token", env.server.URL, env.budiID), env.admin, nil)
	if status != 200 || asStr(reset["token"]) == env.budi {
		t.Fatalf("reset token %d %v", status, reset)
	}
	if status, _ = call(t, "PATCH", fmt.Sprintf("%s/api/members/%d", env.server.URL, env.adminID), env.admin, map[string]any{"role": "member"}); status != 400 {
		t.Fatalf("admin terakhir tidak boleh diturunkan: %d", status)
	}
	if status, _ = call(t, "GET", env.server.URL+"/api/state", sari, nil); status != 200 {
		t.Fatalf("sari masih aktif: %d", status)
	}
}

func TestMessagesReactionsSearchReads(t *testing.T) {
	env := setupEnv(t)
	base := env.server.URL
	status, sent := call(t, "POST", base+"/api/rooms/1/messages", env.admin, map[string]any{"body": "Halo @Budi dari admin"})
	if status != 201 {
		t.Fatalf("kirim %d %v", status, sent)
	}
	message := asMap(sent["message"])
	msgID := num(message["id"])
	if asStr(message["sender"]) != "Admin" || num(message["room_id"]) != 1 {
		t.Fatalf("pesan tidak sesuai: %v", message)
	}
	_, state := call(t, "GET", base+"/api/state", env.budi, nil)
	room := asMap(asList(state["rooms"])[0])
	if num(room["unread"]) < 1 {
		t.Fatalf("unread harus >=1: %v", room)
	}
	status, reply := call(t, "POST", base+"/api/rooms/1/messages", env.budi, map[string]any{"body": "Balasan budi", "reply_id": msgID})
	if status != 201 || num(asMap(reply["message"])["reply_id"]) != msgID {
		t.Fatalf("balasan %d %v", status, reply)
	}
	replyID := num(asMap(reply["message"])["id"])
	if status, _ = call(t, "POST", base+"/api/reads", env.budi, map[string]any{"room_id": 1, "last_id": replyID}); status != 200 {
		t.Fatalf("reads %d", status)
	}
	_, state = call(t, "GET", base+"/api/state", env.budi, nil)
	if num(asMap(asList(state["rooms"])[0])["unread"]) != 0 {
		t.Fatalf("unread harus 0: %v", state["rooms"])
	}
	status, reacted := call(t, "POST", fmt.Sprintf("%s/api/messages/%d/reactions", base, msgID), env.budi, map[string]any{"emoji": "🔥"})
	if status != 200 {
		t.Fatalf("reaksi %d %v", status, reacted)
	}
	reactions := asMap(asMap(reacted["message"])["reactions"])
	if len(asList(reactions["🔥"])) != 1 {
		t.Fatalf("reaksi tidak tersimpan: %v", reactions)
	}
	_, reacted = call(t, "POST", fmt.Sprintf("%s/api/messages/%d/reactions", base, msgID), env.budi, map[string]any{"emoji": "🔥"})
	if len(asMap(asMap(reacted["message"])["reactions"])) != 0 {
		t.Fatalf("toggle reaksi gagal: %v", reacted)
	}
	if status, _ = call(t, "PATCH", fmt.Sprintf("%s/api/messages/%d", base, msgID), env.budi, map[string]any{"body": "retas"}); status != 403 {
		t.Fatalf("member tidak boleh edit pesan admin: %d", status)
	}
	status, edited := call(t, "PATCH", fmt.Sprintf("%s/api/messages/%d", base, msgID), env.admin, map[string]any{"body": "Halo diedit"})
	if status != 200 || num(asMap(edited["message"])["edited_at"]) == 0 {
		t.Fatalf("edit %d %v", status, edited)
	}
	_, found := call(t, "GET", base+"/api/rooms/1/messages?q=diedit", env.budi, nil)
	if len(asList(found["messages"])) != 1 {
		t.Fatalf("cari gagal: %v", found)
	}
	_, page := call(t, "GET", fmt.Sprintf("%s/api/rooms/1/messages?after=%d", base, msgID), env.budi, nil)
	foundReply := false
	for _, item := range asList(page["messages"]) {
		if num(asMap(item)["id"]) == replyID {
			foundReply = true
		}
	}
	if !foundReply {
		t.Fatalf("delta after gagal: %v", page)
	}
	if status, _ = call(t, "DELETE", fmt.Sprintf("%s/api/messages/%d", base, replyID), env.admin, nil); status != 200 {
		t.Fatalf("hapus %d", status)
	}
	_, page = call(t, "GET", fmt.Sprintf("%s/api/rooms/1/messages?after=%d", base, msgID), env.budi, nil)
	if len(asList(page["messages"])) != 0 {
		t.Fatalf("hapus gagal: %v", page)
	}
	if status, _ = call(t, "POST", base+"/api/rooms/1/messages", env.admin, map[string]any{"body": ""}); status != 400 {
		t.Fatalf("pesan kosong harus 400: %d", status)
	}
}

func TestMethodOverride(t *testing.T) {
	env := setupEnv(t)
	status, sent := call(t, "POST", env.server.URL+"/api/rooms/1/messages", env.admin, map[string]any{"body": "awal"})
	if status != 201 {
		t.Fatalf("kirim %d %v", status, sent)
	}
	msgID := num(asMap(sent["message"])["id"])
	raw, _ := json.Marshal(map[string]any{"body": "ubah"})
	req, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/messages/%d", env.server.URL, msgID), bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+env.admin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-HTTP-Method-Override", "PATCH")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var edited map[string]any
	json.NewDecoder(res.Body).Decode(&edited)
	if res.StatusCode != 200 || asStr(asMap(edited["message"])["body"]) != "ubah" {
		t.Fatalf("override PATCH %d %v", res.StatusCode, edited)
	}
}

func TestFiles(t *testing.T) {
	env := setupEnv(t)
	base := env.server.URL
	raw := []byte("isipalsu-gambar")
	request, _ := http.NewRequest("POST", base+"/api/files?name="+url.QueryEscape("foto 1.png"), bytes.NewReader(raw))
	request.Header.Set("Authorization", "Bearer "+env.budi)
	request.Header.Set("Content-Type", "image/png")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var uploaded map[string]any
	json.NewDecoder(response.Body).Decode(&uploaded)
	if response.StatusCode != 201 {
		t.Fatalf("upload %d %v", response.StatusCode, uploaded)
	}
	fileID := num(asMap(uploaded["file"])["id"])
	status, sent := call(t, "POST", base+"/api/rooms/1/messages", env.budi, map[string]any{"body": "", "file_id": fileID})
	if status != 201 || asStr(asMap(asMap(sent["message"])["file"])["name"]) != "foto 1.png" {
		t.Fatalf("pesan file %d %v", status, sent)
	}
	fileURL := fmt.Sprintf("%s/api/files/%d?token=%s", base, fileID, url.QueryEscape(env.budi))
	fileResponse, err := http.Get(fileURL)
	if err != nil {
		t.Fatal(err)
	}
	defer fileResponse.Body.Close()
	got, _ := io.ReadAll(fileResponse.Body)
	if fileResponse.StatusCode != 200 || !bytes.Equal(got, raw) || fileResponse.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("unduh file %d %q", fileResponse.StatusCode, got)
	}
	unauth, err := http.Get(fmt.Sprintf("%s/api/files/%d", base, fileID))
	if err != nil {
		t.Fatal(err)
	}
	unauth.Body.Close()
	if unauth.StatusCode != 401 {
		t.Fatalf("file tanpa token harus 401: %d", unauth.StatusCode)
	}
}

func TestEventsStream(t *testing.T) {
	env := setupEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	target := fmt.Sprintf("%s/api/events?token=%s&since=0", env.server.URL, url.QueryEscape(env.budi))
	request, _ := http.NewRequestWithContext(ctx, "GET", target, nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("sse header %d %s", response.StatusCode, response.Header.Get("Content-Type"))
	}
	lines := make(chan string, 32)
	go func() {
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	select {
	case line := <-lines:
		if !strings.Contains(line, `"type":"hello"`) {
			t.Fatalf("event pertama harus hello: %s", line)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tidak menerima hello")
	}
	go func() {
		raw, _ := json.Marshal(map[string]any{"body": "siaran langsung"})
		req, err := http.NewRequest("POST", env.server.URL+"/api/rooms/1/messages", bytes.NewReader(raw))
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+env.admin)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err == nil {
			res.Body.Close()
		}
	}()
	found := false
	deadline := time.After(3 * time.Second)
	for !found {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("stream tertutup")
			}
			if strings.HasPrefix(line, "data: ") && strings.Contains(line, "siaran langsung") && strings.Contains(line, `"type":"message"`) {
				found = true
			}
		case <-deadline:
			t.Fatal("tidak menerima event pesan")
		}
	}
}

func TestCLI(t *testing.T) {
	env := setupEnv(t)
	dir := t.TempDir()
	binary := filepath.Join(dir, "museng")
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build cli: %v %s", err, output)
	}
	readd := exec.Command(binary, "add", "CLIUser", "--role", "admin", "--data", filepath.Join(dir, "data"))
	output, err := readd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), `"token"`) {
		t.Fatalf("add gagal: %v %s", err, output)
	}
	run := func(args ...string) string {
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), "MUSENG_URL="+env.server.URL, "MUSENG_TOKEN="+env.budi, "HOME="+dir)
		result, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cli %v gagal: %v %s", args, err, result)
		}
		return string(result)
	}
	if out := run("post", "--room", "umum", "dari", "bridge"); !strings.Contains(out, "dari bridge") {
		t.Fatalf("post: %s", out)
	}
	out := run("check", "--room", "umum", "--json")
	if !strings.Contains(out, "dari bridge") {
		t.Fatalf("check: %s", out)
	}
	if out = run("members"); !strings.Contains(out, "Admin") {
		t.Fatalf("members: %s", out)
	}
	if out = run("rooms"); !strings.Contains(out, "umum") {
		t.Fatalf("rooms: %s", out)
	}
	if out = run("search", "bridge"); !strings.Contains(out, "dari bridge") {
		t.Fatalf("search: %s", out)
	}
}

func TestStaticAndPersistence(t *testing.T) {
	dir := t.TempDir()
	srv, err := newServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	response, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if !strings.Contains(string(raw), "museng") || strings.Contains(string(raw), "//") {
		t.Fatalf("halaman awal tidak valid")
	}
	for _, path := range []string{"/app.js", "/style.css", "/manifest.webmanifest", "/sw.js", "/icon-192.png", "/icon-512.png"} {
		res, err := http.Get(ts.URL + path)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("static %s gagal", path)
		}
		res.Body.Close()
	}
	if status, _ := call(t, "GET", ts.URL+"/../go.mod", "", nil); status != 404 {
		t.Fatalf("path traversal harus 404: %d", status)
	}
	call(t, "POST", ts.URL+"/api/setup", "", map[string]any{"name": "Admin"})
	token := newToken()
	srv.store.mu.Lock()
	srv.store.data.Members[0].TokenHash = hashToken(token)
	srv.store.saveLocked()
	roomID := srv.store.data.Rooms[0].ID
	srv.store.mu.Unlock()
	status, _ := call(t, "POST", fmt.Sprintf("%s/api/rooms/%d/messages", ts.URL, roomID), token, map[string]any{"body": "tersimpan"})
	if status != 201 {
		t.Fatalf("kirim gagal: %d", status)
	}
	ts.Close()
	reloaded, err := newServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.store.data.Members) != 1 || len(reloaded.store.data.Messages) != 1 {
		t.Fatalf("persistensi gagal: %+v", reloaded.store.data)
	}
	if reloaded.store.data.Messages[0].Body != "tersimpan" {
		t.Fatalf("isi pesan berubah: %+v", reloaded.store.data.Messages[0])
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
}
