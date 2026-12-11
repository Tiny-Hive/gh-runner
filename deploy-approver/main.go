package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// --- Config ---

type Config struct {
	BotToken       string
	NotifyChatID   int64
	ApprovedUsers  map[int64]bool // empty = anyone can approve
	ListenAddr     string
	TimeoutMinutes int
}

func loadConfig() Config {
	chatID, _ := strconv.ParseInt(os.Getenv("NOTIFY_CHAT_ID"), 10, 64)
	approved := make(map[int64]bool)
	if ids := os.Getenv("APPROVED_USER_IDS"); ids != "" {
		for _, s := range strings.Split(ids, ",") {
			if id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
				approved[id] = true
			}
		}
	}
	timeout := 30
	if t, err := strconv.Atoi(os.Getenv("TIMEOUT_MINUTES")); err == nil && t > 0 {
		timeout = t
	}
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8090"
	}
	return Config{
		BotToken:       os.Getenv("TG_BOT_TOKEN"),
		NotifyChatID:   chatID,
		ApprovedUsers:  approved,
		ListenAddr:     addr,
		TimeoutMinutes: timeout,
	}
}

// --- Telegram API types ---

type TGUpdate struct {
	UpdateID      int64          `json:"update_id"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

type CallbackQuery struct {
	ID      string  `json:"id"`
	From    TGUser  `json:"from"`
	Message *TGMsg  `json:"message,omitempty"`
	Data    string  `json:"data"`
}

type TGUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

type TGMsg struct {
	MessageID int64  `json:"message_id"`
	Chat      TGChat `json:"chat"`
}

type TGChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

// --- Telegram API helpers ---

func tgAPI(token, method string, body any) (json.RawMessage, error) {
	url := fmt.Sprintf("https://api.telegram.org/bot%s/%s", token, method)
	data, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var result struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Desc   string          `json:"description"`
	}
	json.Unmarshal(raw, &result)
	if !result.OK {
		return nil, fmt.Errorf("tg %s: %s", method, result.Desc)
	}
	return result.Result, nil
}

func sendInlineKeyboard(token string, chatID int64, text string, buttons [][]InlineButton) (int64, error) {
	body := map[string]any{
		"chat_id":      chatID,
		"text":         text,
		"parse_mode":   "MarkdownV2",
		"reply_markup": map[string]any{"inline_keyboard": buttons},
	}
	raw, err := tgAPI(token, "sendMessage", body)
	if err != nil {
		return 0, err
	}
	var msg struct{ MessageID int64 `json:"message_id"` }
	json.Unmarshal(raw, &msg)
	return msg.MessageID, nil
}

func editMessage(token string, chatID, msgID int64, text string) {
	tgAPI(token, "editMessageText", map[string]any{
		"chat_id":    chatID,
		"message_id": msgID,
		"text":       text,
		"parse_mode": "MarkdownV2",
	})
}

func answerCallback(token, callbackID, text string) {
	tgAPI(token, "answerCallbackQuery", map[string]any{
		"callback_query_id": callbackID,
		"text":              text,
	})
}

type InlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

// --- Pending deploy ---

type PendingDeploy struct {
	ID        string
	Image     string
	Tag       string
	Namespace string
	Deploy    string
	SHA       string
	ChatID    int64
	MsgID     int64
	CreatedAt time.Time
	Done      chan string // "approved" or "skipped" or "timeout"
	cancel    context.CancelFunc
}

type DeployManager struct {
	mu      sync.Mutex
	pending map[string]*PendingDeploy
	cfg     Config
}

func NewDeployManager(cfg Config) *DeployManager {
	return &DeployManager{pending: make(map[string]*PendingDeploy), cfg: cfg}
}

func (dm *DeployManager) Add(d *PendingDeploy) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(dm.cfg.TimeoutMinutes)*time.Minute)
	d.cancel = cancel
	dm.mu.Lock()
	dm.pending[d.ID] = d
	dm.mu.Unlock()

	go func() {
		<-ctx.Done()
		dm.mu.Lock()
		if _, ok := dm.pending[d.ID]; ok {
			delete(dm.pending, d.ID)
			dm.mu.Unlock()
			d.Done <- "timeout"
		} else {
			dm.mu.Unlock()
		}
	}()
}

func (dm *DeployManager) HandleCallback(id, action string) (*PendingDeploy, bool) {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	d, ok := dm.pending[id]
	if !ok {
		return nil, false
	}
	delete(dm.pending, id)
	d.cancel()
	if action == "approve" {
		d.Done <- "approved"
	} else {
		d.Done <- "skipped"
	}
	return d, true
}

// --- Webhook handler ---

type WebhookPayload struct {
	Image     string `json:"image"`     // e.g. "control-plane/api"
	Tag       string `json:"tag"`       // e.g. "staging-abc1234"
	SHA       string `json:"sha"`       // commit sha
	Namespace string `json:"namespace"` // e.g. "tiny-hive-prod"
	Deploy    string `json:"deploy"`    // e.g. "control-plane-api,control-plane-web"
	Repo      string `json:"repo"`      // e.g. "Tiny-Hive/control-plane"
	Branch    string `json:"branch"`    // e.g. "staging"
	Message   string `json:"message"`   // commit message
	ChatID    int64  `json:"chat_id"`   // override notify chat
}

func escMD2(s string) string {
	replacer := strings.NewReplacer(
		"_", "\\_", "*", "\\*", "[", "\\[", "]", "\\]",
		"(", "\\(", ")", "\\)", "~", "\\~", "`", "\\`",
		">", "\\>", "#", "\\#", "+", "\\+", "-", "\\-",
		"=", "\\=", "|", "\\|", "{", "\\{", "}", "\\}",
		".", "\\.", "!", "\\!",
	)
	return replacer.Replace(s)
}

func kubectlRollout(namespace string, deploys []string) (string, error) {
	args := []string{"rollout", "restart", "-n", namespace}
	for _, d := range deploys {
		args = append(args, "deploy/"+strings.TrimSpace(d))
	}
	cmd := exec.Command("kubectl", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), err
	}

	for _, d := range deploys {
		wait := exec.Command("kubectl", "rollout", "status", "deploy/"+strings.TrimSpace(d), "-n", namespace, "--timeout=120s")
		wout, werr := wait.CombinedOutput()
		if werr != nil {
			return string(wout), werr
		}
	}
	return "OK", nil
}

func main() {
	// before anything can log: no line may carry the bot token (#737)
	log.SetOutput(redactWriter{w: os.Stderr})
	cfg := loadConfig()
	if cfg.BotToken == "" {
		log.Fatal("TG_BOT_TOKEN required")
	}
	if cfg.NotifyChatID == 0 {
		log.Fatal("NOTIFY_CHAT_ID required")
	}

	dm := NewDeployManager(cfg)
	var idCounter int64

	// --- HTTP webhook from CI ---
	http.HandleFunc("/webhook", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", 405)
			return
		}
		var p WebhookPayload
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if p.Namespace == "" || p.Deploy == "" || p.SHA == "" {
			http.Error(w, "namespace, deploy, sha required", 400)
			return
		}

		idCounter++
		deployID := fmt.Sprintf("d%d", idCounter)
		chatID := cfg.NotifyChatID
		if p.ChatID != 0 {
			chatID = p.ChatID
		}

		shortSHA := p.SHA
		if len(shortSHA) > 7 {
			shortSHA = shortSHA[:7]
		}
		msg := p.Message
		if len(msg) > 80 {
			msg = msg[:80]
		}

		text := fmt.Sprintf("🚀 *New build ready*\n\n`%s` \\| `%s`\n%s\n\nNamespace: `%s`\nDeploy: `%s`",
			escMD2(shortSHA), escMD2(p.Branch), escMD2(msg), escMD2(p.Namespace), escMD2(p.Deploy))

		buttons := [][]InlineButton{{
			{Text: "✅ Deploy", CallbackData: deployID + ":approve"},
			{Text: "❌ Skip", CallbackData: deployID + ":skip"},
		}}

		msgID, err := sendInlineKeyboard(cfg.BotToken, chatID, text, buttons)
		if err != nil {
			log.Printf("send TG failed: %v", err)
			http.Error(w, redactString(err.Error()), 502)
			return
		}

		pending := &PendingDeploy{
			ID:        deployID,
			Image:     p.Image,
			Tag:       p.Tag,
			Namespace: p.Namespace,
			Deploy:    p.Deploy,
			SHA:       p.SHA,
			ChatID:    chatID,
			MsgID:     msgID,
			CreatedAt: time.Now(),
			Done:      make(chan string, 1),
		}
		dm.Add(pending)

		// Wait for approval async, respond to CI immediately
		go func() {
			result := <-pending.Done
			deploys := strings.Split(pending.Deploy, ",")

			switch result {
			case "approved":
				editMessage(cfg.BotToken, pending.ChatID, pending.MsgID,
					fmt.Sprintf("⏳ Deploying `%s` to `%s`\\.\\.\\.", escMD2(shortSHA), escMD2(pending.Namespace)))

				out, err := kubectlRollout(pending.Namespace, deploys)
				if err != nil {
					editMessage(cfg.BotToken, pending.ChatID, pending.MsgID,
						fmt.Sprintf("❌ Deploy failed: `%s`\n```\n%s\n```", escMD2(shortSHA), escMD2(out)))
					log.Printf("deploy failed: %v — %s", err, out)
				} else {
					editMessage(cfg.BotToken, pending.ChatID, pending.MsgID,
						fmt.Sprintf("✅ Deployed `%s` to `%s`", escMD2(shortSHA), escMD2(pending.Namespace)))
					log.Printf("deployed %s to %s", shortSHA, pending.Namespace)
				}

			case "skipped":
				editMessage(cfg.BotToken, pending.ChatID, pending.MsgID,
					fmt.Sprintf("⏭ Skipped `%s`", escMD2(shortSHA)))

			case "timeout":
				editMessage(cfg.BotToken, pending.ChatID, pending.MsgID,
					fmt.Sprintf("⏰ Timeout — skipped `%s`", escMD2(shortSHA)))
			}
		}()

		w.WriteHeader(200)
		json.NewEncoder(w).Encode(map[string]string{"id": deployID, "status": "pending"})
	})

	// --- Health ---
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})

	// --- TG long-polling ---
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		var offset int64
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}

			body := map[string]any{"offset": offset, "timeout": 30, "allowed_updates": []string{"callback_query"}}
			raw, err := tgAPI(cfg.BotToken, "getUpdates", body)
			if err != nil {
				log.Printf("getUpdates error: %v", err)
				time.Sleep(3 * time.Second)
				continue
			}

			var updates []TGUpdate
			json.Unmarshal(raw, &updates)

			for _, u := range updates {
				offset = u.UpdateID + 1
				if u.CallbackQuery == nil {
					continue
				}

				cb := u.CallbackQuery
				parts := strings.SplitN(cb.Data, ":", 2)
				if len(parts) != 2 {
					answerCallback(cfg.BotToken, cb.ID, "❓ Unknown")
					continue
				}
				deployID, action := parts[0], parts[1]

				// Check approval in group chats
				if cb.Message != nil && cb.Message.Chat.Type != "private" && len(cfg.ApprovedUsers) > 0 {
					if !cfg.ApprovedUsers[cb.From.ID] {
						answerCallback(cfg.BotToken, cb.ID, "⛔ Not authorized")
						continue
					}
				}

				pending, ok := dm.HandleCallback(deployID, action)
				if !ok {
					answerCallback(cfg.BotToken, cb.ID, "⏰ Expired or already handled")
					continue
				}

				who := cb.From.FirstName
				if cb.From.Username != "" {
					who = "@" + cb.From.Username
				}

				if action == "approve" {
					answerCallback(cfg.BotToken, cb.ID, fmt.Sprintf("✅ Deploying! (%s)", who))
					log.Printf("approved by %s (id=%d) deploy=%s", who, cb.From.ID, pending.ID)
				} else {
					answerCallback(cfg.BotToken, cb.ID, fmt.Sprintf("⏭ Skipped (%s)", who))
					log.Printf("skipped by %s (id=%d) deploy=%s", who, cb.From.ID, pending.ID)
				}
			}
		}
	}()

	// --- Start HTTP server ---
	srv := &http.Server{Addr: cfg.ListenAddr}
	go func() {
		log.Printf("deploy-approver listening on %s (notify chat=%d, timeout=%dm)", cfg.ListenAddr, cfg.NotifyChatID, cfg.TimeoutMinutes)
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	// --- Graceful shutdown ---
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println("shutting down...")
	cancel()
	srv.Shutdown(context.Background())
}
