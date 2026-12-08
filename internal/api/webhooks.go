package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
)

// Webhook is a workspace's webhook: where Vora POSTs the events it names.
// Secret is set only in create's and rotate's answers.
type Webhook struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Events    []string `json:"events"`
	CreatedAt string   `json:"created_at"`
	Secret    string   `json:"secret"`

	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes a webhook and keeps its JSON in Raw.
func (w *Webhook) UnmarshalJSON(b []byte) error {
	type plain Webhook
	if err := json.Unmarshal(b, (*plain)(w)); err != nil {
		return err
	}
	w.Raw = slices.Clone(b)
	return nil
}

// WebhookEvent is an event a webhook can subscribe to.
type WebhookEvent struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// Delivery is one POST of an event to a webhook. ResponseCode is nil when
// the receiver couldn't be reached.
type Delivery struct {
	ID             string `json:"id"`
	Event          string `json:"event"`
	Status         string `json:"status"`
	ResponseCode   *int   `json:"response_code"`
	LatencyMS      *int   `json:"latency_ms"`
	Error          string `json:"error"`
	RedeliveryOfID string `json:"redelivery_of_id"`
	InsertedAt     string `json:"inserted_at"`
}

// WebhookTest is POST /webhooks/<id>/test: Delivered is a 2xx; Status is
// the receiver's HTTP code, nil when it couldn't be reached.
type WebhookTest struct {
	Delivered bool `json:"delivered"`
	Status    *int `json:"status"`

	Raw json.RawMessage `json:"-"`
}

// Webhooks is GET /webhooks, every page.
func (t *Tenant) Webhooks(ctx context.Context) (*Page[Webhook], error) {
	return List[Webhook](ctx, t.Client, t.Path("/webhooks"), nil, true)
}

// WebhookEvents is GET /webhooks/events: what a webhook can subscribe to.
func (t *Tenant) WebhookEvents(ctx context.Context) ([]WebhookEvent, []byte, error) {
	var out struct {
		Data []WebhookEvent `json:"data"`
	}
	raw, err := t.Client.Get(ctx, t.Path("/webhooks/events"), nil, &out)
	if err != nil {
		return nil, nil, err
	}
	return out.Data, raw, nil
}

// Webhook is GET /webhooks/<id>; id is a full id.
func (t *Tenant) Webhook(ctx context.Context, id string) (*Webhook, []byte, error) {
	return t.webhook(ctx, http.MethodGet, "/webhooks/"+Seg(id), nil)
}

// CreateWebhook is POST /webhooks; the answer carries the secret.
func (t *Tenant) CreateWebhook(ctx context.Context, name, url string, events []string) (*Webhook, []byte, error) {
	return t.webhook(ctx, http.MethodPost, "/webhooks", map[string]any{"name": name, "url": url, "events": events})
}

// UpdateWebhook is PATCH /webhooks/<id> with any of name, url, events.
func (t *Tenant) UpdateWebhook(ctx context.Context, id string, body map[string]any) (*Webhook, []byte, error) {
	return t.webhook(ctx, http.MethodPatch, "/webhooks/"+Seg(id), body)
}

// RotateWebhook is POST /webhooks/<id>/rotate: a new secret, in the answer.
func (t *Tenant) RotateWebhook(ctx context.Context, id string) (*Webhook, []byte, error) {
	return t.webhook(ctx, http.MethodPost, "/webhooks/"+Seg(id)+"/rotate", map[string]any{})
}

func (t *Tenant) webhook(ctx context.Context, method, suffix string, body map[string]any) (*Webhook, []byte, error) {
	var w Webhook
	var b any
	if body != nil {
		b = body
	}
	raw, err := t.Client.Send(ctx, method, t.Path(suffix), nil, b, &w)
	if err != nil {
		return nil, nil, err
	}
	return &w, raw, nil
}

// TestWebhook is POST /webhooks/<id>/test: Vora sends webhook.test.
func (t *Tenant) TestWebhook(ctx context.Context, id string) (*WebhookTest, error) {
	var w WebhookTest
	raw, err := t.Client.Send(ctx, http.MethodPost, t.Path("/webhooks/"+Seg(id)+"/test"), nil, map[string]any{}, &w)
	if err != nil {
		return nil, err
	}
	w.Raw = raw
	return &w, nil
}

// DeleteWebhook is DELETE /webhooks/<id>.
func (t *Tenant) DeleteWebhook(ctx context.Context, id string) error {
	_, err := t.Client.Send(ctx, http.MethodDelete, t.Path("/webhooks/"+Seg(id)), nil, nil, nil)
	return err
}

// Deliveries is GET /webhooks/<id>/deliveries, newest first.
func (t *Tenant) Deliveries(ctx context.Context, id string, q Query, all bool) (*Page[Delivery], error) {
	return List[Delivery](ctx, t.Client, t.Path("/webhooks/"+Seg(id)+"/deliveries"), q, all)
}

// Redeliver is POST /webhooks/<id>/deliveries/<delivery>/redeliver: the
// same payload, sent again and freshly signed.
func (t *Tenant) Redeliver(ctx context.Context, id, deliveryID string) ([]byte, error) {
	return t.Client.Send(ctx, http.MethodPost, t.Path("/webhooks/"+Seg(id)+"/deliveries/"+Seg(deliveryID)+"/redeliver"), nil, map[string]any{}, nil)
}
