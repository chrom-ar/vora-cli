package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestWebhookRoutes(t *testing.T) {
	const id = "7f0b1c2d-dddd-4ddd-8ddd-dddddddddddd"
	const delivery = "7f0b1c2d-ffff-4fff-8fff-ffffffffffff"
	h := wsPath + "/webhooks"
	tr, f := tenant(t, map[string][]*answer{
		"GET " + h:                            {ok(body(t, "webhooks.list.ok"))},
		"GET " + h + "/events":                {ok(body(t, "webhooks.events.ok"))},
		"GET " + h + "/" + id:                 {ok(body(t, "webhooks.show.ok"))},
		"POST " + h:                           {{status: http.StatusCreated, body: body(t, "webhooks.create.ok")}},
		"PATCH " + h + "/" + id:               {{status: http.StatusUnprocessableEntity, body: body(t, "webhooks.update.invalid")}},
		"POST " + h + "/" + id + "/rotate":    {ok(body(t, "webhooks.rotate.ok"))},
		"POST " + h + "/" + id + "/test":      {ok(body(t, "webhooks.test.unreachable"))},
		"DELETE " + h + "/" + id:              {{status: http.StatusNoContent}},
		"GET " + h + "/" + id + "/deliveries": {ok(body(t, "webhooks.deliveries.ok"))},
		"POST " + h + "/" + id + "/deliveries/" + delivery + "/redeliver": {{status: http.StatusAccepted, body: `{}`}},
	})
	ctx := context.Background()
	list, err := tr.Webhooks(ctx)
	if err != nil || len(list.Items) != 1 || list.Items[0].Name != "Triage agent" {
		t.Fatalf("webhooks = %+v, %v", list, err)
	}
	events, _, err := tr.WebhookEvents(ctx)
	if err != nil || len(events) != 6 || events[0].Name != "attempt.proved" || events[0].Label != "Proved" {
		t.Fatalf("events = %+v, %v", events, err)
	}
	w, _, err := tr.Webhook(ctx, id)
	if err != nil || w.URL != "https://agent.example.com/vora" || len(w.Events) != 1 || w.Secret != "" || w.Raw == nil {
		t.Fatalf("webhook = %+v, %v", w, err)
	}
	w, _, err = tr.CreateWebhook(ctx, "Triage agent", "https://agent.example.com/vora", []string{"scan.finished", "scan.failed"})
	if err != nil || w.Secret == "" {
		t.Fatalf("create = %+v, %v", w, err)
	}
	if want := `{"events":["scan.finished","scan.failed"],"name":"Triage agent","url":"https://agent.example.com/vora"}`; f.calls[3].Body != want {
		t.Errorf("create body = %s", f.calls[3].Body)
	}
	var apiErr *Error
	if _, _, err = tr.UpdateWebhook(ctx, id, map[string]any{"url": "http://agent.example.com/vora"}); !errors.As(err, &apiErr) || apiErr.Code != "invalid" || apiErr.Fields["url"] == nil {
		t.Errorf("update = %v", err)
	}
	if w, _, err = tr.RotateWebhook(ctx, id); err != nil || w.Secret == "" {
		t.Fatalf("rotate = %+v, %v", w, err)
	}
	test, err := tr.TestWebhook(ctx, id)
	if err != nil || test.Delivered || test.Status != nil || test.Raw == nil {
		t.Fatalf("test = %+v, %v", test, err)
	}
	if err = tr.DeleteWebhook(ctx, id); err != nil {
		t.Fatal(err)
	}
	ds, err := tr.Deliveries(ctx, id, nil, false)
	if err != nil || len(ds.Items) != 1 || ds.Items[0].ResponseCode == nil || *ds.Items[0].ResponseCode != 200 || ds.Items[0].Event != "scan.finished" {
		t.Fatalf("deliveries = %+v, %v", ds, err)
	}
	if _, err = tr.Redeliver(ctx, id, delivery); err != nil {
		t.Fatal(err)
	}
	for i, want := range map[int]string{5: `{}`, 6: `{}`, 9: `{}`} {
		if f.calls[i].Body != want {
			t.Errorf("call %d body = %s", i, f.calls[i].Body)
		}
	}
}
