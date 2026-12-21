package store

import "testing"

func TestManagementSessionUpgrade(t *testing.T) {
	dir := t.TempDir()
	legacyDB(t, dir, 9, `
 INSERT INTO accounts (id,name,role,created_at) VALUES (1,'alice','admin',1);
 INSERT INTO sessions (token_hash,account_id,created_at,last_used_at,expires_at) VALUES ('old-hash',1,10,20,30);
 `)
	for _, stage := range []string{"upgrade", "restart"} {
		t.Run(stage, func(t *testing.T) {
			s := open(t, dir)
			sess := must(s.GetSessionByHash(t.Context(), "old-hash"))(t)
			if sess.Client != "cli" || sess.CreatedAt != 10 || sess.LastUsedAt != 20 || sess.ExpiresAt != 30 || sess.AccountID != 1 {
				t.Fatalf("session changed: %+v", sess)
			}
		})
	}
}
