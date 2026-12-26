package in

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/stretchr/testify/assert"
)

// signed is the header Pluggy sends with a webhook.
func signed(body, secret string) map[string]string {
	at := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(at + "." + body))

	return map[string]string{pluggy.SignatureHeader: "t=" + at + ",v1=" + hex.EncodeToString(mac.Sum(nil))}
}

// TestReceiveWebhook tests that only what Pluggy signed is read, without a token.
func TestReceiveWebhook(t *testing.T) {
	const event = `{"event":"item/updated","eventId":"e1","itemId":"item"}`

	s := ready(t)
	s.connections.EXPECT().UpdateStatus(whatever, "item", "ACTIVE").Return(nil)

	status, body := s.send("POST", "/webhooks/pluggy", event, signed(event, webhookSecret))
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"status":"received","eventId":"e1"}`, body)

	for _, headers := range []map[string]string{nil, signed(event, "other"), signed("{}", webhookSecret)} {
		status, body = s.send("POST", "/webhooks/pluggy", event, headers)
		assert.Equal(t, 401, status)
		assert.JSONEq(t, `{"error":"invalid webhook signature"}`, body)
	}

	for sent, want := range map[string]int{`{`: 400, `{}`: 400, `{"event":"item/updated","clientId":"other"}`: 401} {
		status, _ = s.send("POST", "/webhooks/pluggy", sent, signed(sent, webhookSecret))
		assert.Equal(t, want, status, sent)
	}

	s.connections.EXPECT().UpdateStatus(whatever, "item", "ACTIVE").Return(errDown)

	status, _ = s.send("POST", "/webhooks/pluggy", event, signed(event, webhookSecret))
	assert.Equal(t, 500, status, "Pluggy sends it again")
}
