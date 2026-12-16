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
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type BotConfig struct {
	BotToken   string
	APIBase    string
	AdminID    int64
	AdminToken string
}

func loadBotConfig() BotConfig {
	token := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	if token == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN is required")
	}
	apiBase := strings.TrimRight(strings.TrimSpace(os.Getenv("NEXUS_API_BASE")), "/")
	if apiBase == "" {
		apiBase = "http://127.0.0.1:8080"
	}
	adminIDStr := strings.TrimSpace(os.Getenv("TELEGRAM_ADMIN_ID"))
	adminID, err := strconv.ParseInt(adminIDStr, 10, 64)
	if err != nil || adminID == 0 {
		log.Fatal("TELEGRAM_ADMIN_ID must be a valid non-zero Telegram user ID")
	}
	return BotConfig{
		BotToken:   token,
		APIBase:    apiBase,
		AdminID:    adminID,
		AdminToken: strings.TrimSpace(os.Getenv("NEXUS_API_TOKEN")),
	}
}

type tgUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		MessageID int64 `json:"message_id"`
		From      struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"from"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		Text string `json:"text"`
	} `json:"message"`
}

type Bot struct {
	cfg    BotConfig
	client *http.Client
}

func (b *Bot) callTG(ctx context.Context, method string, body any) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	url := fmt.Sprintf("https://api.telegram.org/bot%s/%s", b.cfg.BotToken, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

func (b *Bot) sendMessage(ctx context.Context, chatID int64, text string) {
	if _, err := b.callTG(ctx, "sendMessage", map[string]any{"chat_id": chatID, "text": text}); err != nil {
		log.Printf("sendMessage error: %v", err)
	}
}

func (b *Bot) checkBackendHealth(ctx context.Context) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.cfg.APIBase+"/healthz", nil)
	if err != nil {
		return "❌ خطا در ساخت درخواست"
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return "❌ سرور مرکزی در دسترس نیست"
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return "✅ هسته مرکزی NEXUS آنلاین و سالم است"
	}
	return fmt.Sprintf("⚠️ وضعیت نامشخص (کد %d)", resp.StatusCode)
}

func (b *Bot) fetchStats(ctx context.Context) string {
	if b.cfg.AdminToken == "" {
		return "⚠️ متغیر NEXUS_API_TOKEN برای دریافت آمار تنظیم نشده است."
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.cfg.APIBase+"/api/v1/stats/overview", nil)
	if err != nil {
		return "❌ خطا در ساخت درخواست آمار"
	}
	req.Header.Set("Authorization", "Bearer "+b.cfg.AdminToken)
	resp, err := b.client.Do(req)
	if err != nil {
		return "❌ خطا در ارتباط با API آمار"
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("❌ خطای API آمار (کد %d)", resp.StatusCode)
	}
	var st struct {
		TotalUsers     int64 `json:"total_users"`
		ActiveSubs     int64 `json:"active_subs"`
		TotalNodes     int64 `json:"total_nodes"`
		TotalUsedBytes int64 `json:"total_used_bytes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return "❌ خطا در خواندن پاسخ آمار"
	}
	usedGB := float64(st.TotalUsedBytes) / (1024 * 1024 * 1024)
	return fmt.Sprintf("📊 آمار کلی NEXUS VPN:\n• کل کاربران: %d\n• اشتراک‌های فعال: %d\n• نودهای فعال: %d\n• کل مصرف: %.2f GB", st.TotalUsers, st.ActiveSubs, st.TotalNodes, usedGB)
}

func (b *Bot) handleCommand(ctx context.Context, chatID, userID int64, text string) {
	if userID != b.cfg.AdminID {
		b.sendMessage(ctx, chatID, "⛔ دسترسی شما به این ربات مجاز نیست.")
		return
	}
	parts := strings.Fields(strings.TrimSpace(text))
	if len(parts) == 0 {
		return
	}
	switch parts[0] {
	case "/start", "/help":
		b.sendMessage(ctx, chatID, strings.Join([]string{
			"🤖 ربات مدیریت NEXUS VPN فعال است.",
			"• /health — بررسی وضعیت سلامت هسته مرکزی",
			"• /stats — آمار کاربران، اشتراک‌ها، نودها و مصرف",
			"• /info — نمایش آدرس API و شناسه ادمین",
		}, "\n"))
	case "/health":
		b.sendMessage(ctx, chatID, b.checkBackendHealth(ctx))
	case "/stats":
		b.sendMessage(ctx, chatID, b.fetchStats(ctx))
	case "/info":
		b.sendMessage(ctx, chatID, fmt.Sprintf("API Base: %s\nAdmin ID: %d", b.cfg.APIBase, b.cfg.AdminID))
	default:
		b.sendMessage(ctx, chatID, "دستور ناشناخته است. /help را بفرستید.")
	}
}

func (b *Bot) poll(ctx context.Context) {
	var offset int64
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		url := fmt.Sprintf("https://api.telegram.org/bot%s/getUpdates?timeout=25&offset=%d", b.cfg.BotToken, offset)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			time.Sleep(2 * time.Second)
			continue
		}
		resp, err := b.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			time.Sleep(2 * time.Second)
			continue
		}
		var payload struct {
			OK     bool       `json:"ok"`
			Result []tgUpdate `json:"result"`
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err := json.Unmarshal(raw, &payload); err != nil || !payload.OK {
			time.Sleep(2 * time.Second)
			continue
		}
		for _, upd := range payload.Result {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			if upd.Message != nil && upd.Message.Text != "" {
				b.handleCommand(ctx, upd.Message.Chat.ID, upd.Message.From.ID, upd.Message.Text)
			}
		}
	}
}

func main() {
	cfg := loadBotConfig()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	bot := &Bot{
		cfg:    cfg,
		client: &http.Client{Timeout: 35 * time.Second},
	}
	log.Printf("NEXUS Telegram bot started for admin %d", cfg.AdminID)
	bot.poll(ctx)
}