package main

import (
	"encoding/json"
	"net/http"
	"time"
)

type NotificationItem struct {
	ID          int64  `json:"id"`
	ActorID     string `json:"actorId"`
	ActorName   string `json:"actorName"`
	ActorAvatar string `json:"actorAvatar,omitempty"`
	Type        string `json:"type"` // "follow" | "follow_back" | "collab_invite"
	RefID       string `json:"refId,omitempty"`
	Message     string `json:"message"`
	IsRead      bool   `json:"isRead"`
	CreatedAt   int64  `json:"createdAt"`
}

func (s *Server) createNotification(recipientID, actorID, notifType, refID, message string) {
	if recipientID == "" || actorID == "" || recipientID == actorID {
		return
	}
	now := time.Now().UnixMilli()
	_, _ = s.store.db.Exec(`
		INSERT INTO notifications (recipient_id, actor_id, notif_type, ref_id, message, is_read, created_at)
		VALUES (?, ?, ?, ?, ?, 0, ?)`,
		recipientID, actorID, notifType, refID, message, now,
	)
}

func (s *Server) handleGetNotifications(w http.ResponseWriter, r *http.Request) {
	me := s.requestClientID(r)
	var unread int
	_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE recipient_id = ? AND is_read = 0`, me).Scan(&unread)

	rows, err := s.store.db.Query(`
		SELECT id, actor_id, notif_type, ref_id, message, is_read, created_at
		FROM notifications
		WHERE recipient_id = ?
		ORDER BY created_at DESC
		LIMIT 30`, me,
	)
	items := make([]NotificationItem, 0)
	if err == nil {
		for rows.Next() {
			var it NotificationItem
			var readInt int
			if err := rows.Scan(&it.ID, &it.ActorID, &it.Type, &it.RefID, &it.Message, &readInt, &it.CreatedAt); err != nil {
				continue
			}
			it.IsRead = readInt != 0
			items = append(items, it)
		}
		rows.Close()
	}
	for i := range items {
		items[i].ActorName = s.resolveDisplayName(items[i].ActorID)
		items[i].ActorAvatar = s.collabAvatarURL(items[i].ActorID)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"unreadCount": unread,
		"items":       items,
	})
}

func (s *Server) handleMarkNotificationsRead(w http.ResponseWriter, r *http.Request) {
	me := s.requestClientID(r)
	var req struct {
		ID *int64 `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.ID != nil && *req.ID > 0 {
		_, _ = s.store.db.Exec(`UPDATE notifications SET is_read = 1 WHERE recipient_id = ? AND id = ?`, me, *req.ID)
	} else {
		_, _ = s.store.db.Exec(`UPDATE notifications SET is_read = 1 WHERE recipient_id = ? AND is_read = 0`, me)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
