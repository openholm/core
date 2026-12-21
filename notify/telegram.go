package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// telegramBase is the Bot API host.
const telegramBase = "https://api.telegram.org"

type telegram struct {
	token  string
	client *http.Client
	base   string
}

// NewTelegram returns the bot of token; it is unconfigured when token is empty. A nil client uses a default one;
// base "" is the Bot API host (tests point it at a local server).
func NewTelegram(token string, client *http.Client, base string) Telegram {
	if client == nil {
		client = &http.Client{}
	}
	if base == "" {
		base = telegramBase
	}
	return &telegram{token: token, client: client, base: strings.TrimRight(base, "/")}
}

func (t *telegram) Configured() bool { return t.token != "" }

// Send posts text to chatID. Errors never hold the token, which is part of the request URL.
func (t *telegram) Send(ctx context.Context, chatID, text string) error {
	if !t.Configured() {
		return ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	form := url.Values{"chat_id": {chatID}, "text": {text}, "disable_web_page_preview": {"true"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/bot"+t.token+"/sendMessage", strings.NewReader(form.Encode()))
	if err != nil {
		return errors.New("telegram: bad request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := t.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = unwrapNet(ue.Err) // the url.Error text holds the URL, so the token
		}
		return fmt.Errorf("telegram: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 == 2 {
		return nil
	}
	var e struct {
		Description string `json:"description"`
	}
	json.Unmarshal(body, &e)
	if e.Description == "" {
		e.Description = http.StatusText(resp.StatusCode)
	}
	return fmt.Errorf("telegram: %d %s", resp.StatusCode, e.Description)
}
