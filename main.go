package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type bridgeConfig struct {
	base  string
	token string
}

func usage() {
	fmt.Fprintln(os.Stderr, "pemakaian: museng <serve|add|rooms|members|post|check|search> [opsi]")
}

func envOr(key string, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func parseFlags(args []string, valueFlags map[string]*string, boolFlags map[string]*bool) []string {
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "--") {
			name := strings.TrimPrefix(arg, "--")
			if target, ok := valueFlags[name]; ok {
				if i+1 < len(args) {
					*target = args[i+1]
					i++
				}
				continue
			}
			if target, ok := boolFlags[name]; ok {
				*target = true
				continue
			}
		}
		positional = append(positional, arg)
	}
	return positional
}

func cmdServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	host := fs.String("host", "0.0.0.0", "host")
	port := fs.Int("port", 8787, "port")
	data := fs.String("data", envOr("MUSENG_DATA", "data"), "folder data lokal")
	fs.Parse(args)
	srv, err := newServer(*data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	addr := fmt.Sprintf("%s:%d", *host, *port)
	fmt.Printf("museng berjalan di http://%s\n", addr)
	server := &http.Server{Addr: addr, Handler: srv}
	if err := server.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func cmdAdd(args []string) {
	data := envOr("MUSENG_DATA", "data")
	role := "member"
	positional := parseFlags(args, map[string]*string{"data": &data, "role": &role}, nil)
	if len(positional) != 1 {
		fmt.Fprintln(os.Stderr, "pemakaian: museng add NAMA [--role admin] [--data folder]")
		os.Exit(2)
	}
	if role != roleAdmin {
		role = "member"
	}
	store, err := openStore(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	name, err := validName(positional[0], "Nama", 40)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	member, token, err := (&Server{store: store}).createMemberLocked(name, role)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := store.saveLocked(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	raw, _ := json.Marshal(map[string]any{"id": member.ID, "name": member.Name, "role": member.Role, "token": token})
	fmt.Println(string(raw))
}

func readBridgeConfig() bridgeConfig {
	base := os.Getenv("MUSENG_URL")
	token := os.Getenv("MUSENG_TOKEN")
	home, _ := os.UserHomeDir()
	configPath := filepath.Join(home, ".config", "museng", "config")
	if raw, err := os.ReadFile(configPath); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
				continue
			}
			parts := strings.SplitN(line, "=", 2)
			key := strings.TrimSpace(parts[0])
			value := strings.Trim(strings.TrimSpace(parts[1]), "\"'")
			if key == "MUSENG_URL" && base == "" {
				base = value
			}
			if key == "MUSENG_TOKEN" && token == "" {
				token = value
			}
		}
	}
	if base == "" || token == "" {
		fmt.Fprintf(os.Stderr, "Isi MUSENG_URL dan MUSENG_TOKEN di env atau %s\n", configPath)
		os.Exit(1)
	}
	return bridgeConfig{base: strings.TrimRight(base, "/"), token: token}
}

func httpBytes(method string, target string, token string, body io.Reader, contentType string) ([]byte, error) {
	request, err := http.NewRequest(method, target, body)
	if err != nil {
		return nil, err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("gagal terhubung: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 400 {
		message := fmt.Sprintf("HTTP %d", response.StatusCode)
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) == nil {
			if text, ok := parsed["error"].(string); ok {
				message = text
			}
		}
		return nil, fmt.Errorf("%s", message)
	}
	return raw, nil
}

func decodeJSON(raw []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var data map[string]any
	if err := decoder.Decode(&data); err != nil {
		return nil, err
	}
	return data, nil
}

func apiJSON(method string, target string, token string, payload any) (map[string]any, error) {
	var reader io.Reader
	contentType := ""
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
		contentType = "application/json"
	}
	raw, err := httpBytes(method, target, token, reader, contentType)
	if err != nil {
		return nil, err
	}
	return decodeJSON(raw)
}

func mustJSON(method string, target string, token string, payload any) map[string]any {
	data, err := apiJSON(method, target, token, payload)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return data
}

func asMap(value any) map[string]any {
	if data, ok := value.(map[string]any); ok {
		return data
	}
	return map[string]any{}
}

func asList(value any) []any {
	if list, ok := value.([]any); ok {
		return list
	}
	return []any{}
}

func asInt(value any) int64 {
	switch item := value.(type) {
	case json.Number:
		parsed, _ := item.Int64()
		return parsed
	case float64:
		return int64(item)
	case int64:
		return item
	case int:
		return int64(item)
	}
	return 0
}

func asStr(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

func findRoom(base string, token string, name string) map[string]any {
	state := mustJSON("GET", base+"/api/state", token, nil)
	for _, item := range asList(state["rooms"]) {
		room := asMap(item)
		if strconv.FormatInt(asInt(room["id"]), 10) == name || strings.EqualFold(asStr(room["name"]), name) {
			return room
		}
	}
	fmt.Fprintf(os.Stderr, "Ruang tidak ditemukan: %s\n", name)
	os.Exit(1)
	return nil
}

func cmdRooms() {
	cfg := readBridgeConfig()
	state := mustJSON("GET", cfg.base+"/api/state", cfg.token, nil)
	for _, item := range asList(state["rooms"]) {
		room := asMap(item)
		fmt.Printf("%d\t%s\t%s\tunread=%d\n", asInt(room["id"]), asStr(room["name"]), asStr(room["topic"]), asInt(room["unread"]))
	}
}

func cmdMembers() {
	cfg := readBridgeConfig()
	state := mustJSON("GET", cfg.base+"/api/state", cfg.token, nil)
	for _, item := range asList(state["members"]) {
		member := asMap(item)
		status := "offline"
		if online, ok := member["online"].(bool); ok && online {
			status = "online"
		}
		fmt.Printf("%d\t%s\t%s\t%s\n", asInt(member["id"]), asStr(member["name"]), asStr(member["role"]), status)
	}
}

func cmdPost(args []string) {
	roomName := "umum"
	filePath := ""
	reply := ""
	text := parseFlags(args, map[string]*string{"room": &roomName, "file": &filePath, "reply": &reply}, nil)
	cfg := readBridgeConfig()
	room := findRoom(cfg.base, cfg.token, roomName)
	body := strings.TrimSpace(strings.Join(text, " "))
	var fileID int64
	if filePath != "" {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if len(raw) > maxBody {
			fmt.Fprintln(os.Stderr, "File maksimal 10 MB")
			os.Exit(1)
		}
		contentType := mime.TypeByExtension(filepath.Ext(filePath))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		uploadURL := fmt.Sprintf("%s/api/files?name=%s", cfg.base, url.QueryEscape(filepath.Base(filePath)))
		uploaded, err := httpBytes("POST", uploadURL, cfg.token, bytes.NewReader(raw), contentType)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		parsed, err := decodeJSON(uploaded)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fileID = asInt(asMap(parsed["file"])["id"])
	}
	if body == "" && fileID == 0 {
		fmt.Fprintln(os.Stderr, "Teks atau --file diperlukan")
		os.Exit(1)
	}
	payload := map[string]any{"body": body, "file_id": fileID}
	if reply != "" {
		if parsed, err := strconv.ParseInt(reply, 10, 64); err == nil {
			payload["reply_id"] = parsed
		}
	}
	target := fmt.Sprintf("%s/api/rooms/%d/messages", cfg.base, asInt(room["id"]))
	result := mustJSON("POST", target, cfg.token, payload)
	message := asMap(result["message"])
	fmt.Printf("%d\t%s\t%s\n", asInt(message["id"]), asStr(message["sender"]), asStr(message["body"]))
}

func stateFilePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "museng", "state.json")
}

func loadBridgeState() map[string]int64 {
	result := map[string]int64{}
	raw, err := os.ReadFile(stateFilePath())
	if err != nil {
		return result
	}
	var decoded map[string]json.Number
	if json.Unmarshal(raw, &decoded) != nil {
		return result
	}
	for key, value := range decoded {
		parsed, _ := value.Int64()
		result[key] = parsed
	}
	return result
}

func saveBridgeState(state map[string]int64) {
	path := stateFilePath()
	os.MkdirAll(filepath.Dir(path), 0755)
	raw, _ := json.Marshal(state)
	os.WriteFile(path, raw, 0600)
}

func cmdCheck(args []string) {
	roomName := "umum"
	asJSON := false
	parseFlags(args, map[string]*string{"room": &roomName}, map[string]*bool{"json": &asJSON})
	cfg := readBridgeConfig()
	stateDoc := mustJSON("GET", cfg.base+"/api/state", cfg.token, nil)
	var room map[string]any
	for _, item := range asList(stateDoc["rooms"]) {
		candidate := asMap(item)
		if strconv.FormatInt(asInt(candidate["id"]), 10) == roomName || strings.EqualFold(asStr(candidate["name"]), roomName) {
			room = candidate
			break
		}
	}
	if room == nil {
		fmt.Fprintf(os.Stderr, "Ruang tidak ditemukan: %s\n", roomName)
		os.Exit(1)
	}
	roomID := asInt(room["id"])
	state := loadBridgeState()
	key := fmt.Sprintf("%s:%d:%s", cfg.base, roomID, hashToken(cfg.token)[:12])
	lastID := state[key]
	query := url.Values{"after": {strconv.FormatInt(lastID, 10)}, "limit": {"200"}}
	target := fmt.Sprintf("%s/api/rooms/%d/messages?%s", cfg.base, roomID, query.Encode())
	result := mustJSON("GET", target, cfg.token, nil)
	messages := asList(result["messages"])
	var maxID int64
	for _, item := range messages {
		message := asMap(item)
		if asInt(message["id"]) > maxID {
			maxID = asInt(message["id"])
		}
	}
	if maxID > lastID {
		state[key] = maxID
		saveBridgeState(state)
	}
	if asJSON {
		raw, _ := json.Marshal(map[string]any{"room": asStr(room["name"]), "messages": messages})
		fmt.Println(string(raw))
		return
	}
	meID := asInt(asMap(stateDoc["me"])["id"])
	for _, item := range messages {
		message := asMap(item)
		if asInt(message["member_id"]) == meID {
			continue
		}
		suffix := ""
		if file := asMap(message["file"]); len(file) > 0 {
			suffix = fmt.Sprintf(" [file: %s]", asStr(file["name"]))
		}
		fmt.Printf("[%d] %s: %s%s\n", asInt(message["id"]), asStr(message["sender"]), asStr(message["body"]), suffix)
	}
}

func cmdSearch(args []string) {
	roomName := "umum"
	text := parseFlags(args, map[string]*string{"room": &roomName}, nil)
	if len(text) == 0 {
		fmt.Fprintln(os.Stderr, "Kata kunci diperlukan")
		os.Exit(1)
	}
	cfg := readBridgeConfig()
	room := findRoom(cfg.base, cfg.token, roomName)
	query := url.Values{"q": {strings.Join(text, " ")}, "limit": {"50"}}
	target := fmt.Sprintf("%s/api/rooms/%d/messages?%s", cfg.base, asInt(room["id"]), query.Encode())
	result := mustJSON("GET", target, cfg.token, nil)
	for _, item := range asList(result["messages"]) {
		message := asMap(item)
		fmt.Printf("[%d] %s: %s\n", asInt(message["id"]), asStr(message["sender"]), asStr(message["body"]))
	}
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		cmdServe(os.Args[2:])
	case "add":
		cmdAdd(os.Args[2:])
	case "rooms":
		cmdRooms()
	case "members":
		cmdMembers()
	case "post":
		cmdPost(os.Args[2:])
	case "check":
		cmdCheck(os.Args[2:])
	case "search":
		cmdSearch(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
}
