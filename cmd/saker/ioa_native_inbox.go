package main

import (
	"errors"
	"strings"

	"github.com/kksty/saker/internal/api"
)

func (h *hub) nativeInbox(k *kit, participant, after string) ([]api.NativeMessage, error) {
	participant = strings.TrimSpace(participant)
	if k == nil || k.srv == nil || participant == "" {
		return nil, nil
	}
	records, err := h.nativeIOARecords()
	if err != nil {
		if errors.Is(err, errNoIOAObserver) {
			return nil, nil
		}
		return nil, err
	}
	filtered := make([]projectedMessage, 0)
	for _, pm := range projectMessages(k, records) {
		if pm.To == participant && pm.Status == "saved" && strings.TrimSpace(pm.Text) != "" {
			filtered = append(filtered, pm)
		}
	}
	start := 0
	if after = strings.TrimSpace(after); after != "" {
		for i, pm := range filtered {
			if pm.IOAMessageID == after {
				start = i + 1
				break
			}
		}
	}
	out := make([]api.NativeMessage, 0, len(filtered)-start)
	for _, pm := range filtered[start:] {
		replyTo := ""
		if len(pm.RefsMessages) > 0 {
			replyTo = strings.TrimSpace(pm.RefsMessages[0])
		}
		out = append(out, api.NativeMessage{
			IOAMessageID: pm.IOAMessageID,
			EventID:      pm.EventID,
			From:         pm.From,
			FromTitle:    pm.FromTitle,
			To:           pm.To,
			Kind:         pm.Kind,
			Text:         pm.Text,
			CreatedAt:    pm.CreatedAt,
			InReplyTo:    pm.InReplyTo,
			ReplyTo:      replyTo,
			Interrupt:    pm.Interrupt,
			Chain:        append([]string(nil), pm.Chain...),
			ContentType:  pm.ContentType,
			FactRefs:     pm.FactRefs,
			Status:       pm.Status,
		})
	}
	return out, nil
}

func (h *hub) lookupNativeMessage(k *kit, id string) (api.NativeMessage, bool) {
	id = strings.TrimSpace(id)
	if k == nil || k.srv == nil || id == "" {
		return api.NativeMessage{}, false
	}
	records, err := h.nativeIOARecords()
	if err != nil {
		return api.NativeMessage{}, false
	}
	for _, pm := range projectMessages(k, records) {
		if pm.To == "" {
			continue
		}
		if pm.EventID != id && pm.IOAMessageID != id {
			continue
		}
		replyTo := ""
		if len(pm.RefsMessages) > 0 {
			replyTo = strings.TrimSpace(pm.RefsMessages[0])
		}
		return api.NativeMessage{
			IOAMessageID: pm.IOAMessageID,
			EventID:      pm.EventID,
			From:         pm.From,
			FromTitle:    pm.FromTitle,
			To:           pm.To,
			Kind:         pm.Kind,
			Text:         pm.Text,
			CreatedAt:    pm.CreatedAt,
			InReplyTo:    pm.InReplyTo,
			ReplyTo:      replyTo,
			Interrupt:    pm.Interrupt,
			Chain:        append([]string(nil), pm.Chain...),
			ContentType:  pm.ContentType,
			FactRefs:     pm.FactRefs,
			Status:       pm.Status,
		}, true
	}
	return api.NativeMessage{}, false
}
