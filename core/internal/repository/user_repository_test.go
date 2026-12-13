package repository

import (
	"context"
	"testing"

	"github.com/alpkeskin/rota/core/internal/models"
)

func TestProxyUserAllowMCPRoundTrip(t *testing.T) {
	ctx := context.Background()
	users := NewUserRepository(migratedDB(t))
	u, err := users.Create(ctx, models.CreateProxyUserRequest{Username: "agent", Password: "pw-123456", Enabled: true, MaxRetries: 3})
	if err != nil {
		t.Fatal(err)
	}
	if u.AllowMCP {
		t.Fatal("MCP must be off by default")
	}
	on := true
	if _, err := users.Update(ctx, u.ID, models.UpdateProxyUserRequest{AllowMCP: &on}); err != nil {
		t.Fatal(err)
	}
	if got, _ := users.GetByID(ctx, u.ID); got == nil || !got.AllowMCP {
		t.Fatalf("after enabling: %+v", got)
	}
	if _, err := users.Update(ctx, u.ID, models.UpdateProxyUserRequest{MaxRetries: 4}); err != nil {
		t.Fatal(err)
	}
	if got, _ := users.Authenticate(ctx, "agent", "pw-123456"); got == nil || !got.AllowMCP {
		t.Fatalf("an update without the field must keep it; Authenticate got %+v", got)
	}
	list, _ := users.List(ctx)
	if len(list) != 1 || !list[0].AllowMCP {
		t.Fatalf("List: %+v", list)
	}
	created, err := users.Create(ctx, models.CreateProxyUserRequest{Username: "agent2", Password: "pw-123456", Enabled: true, MaxRetries: 3, AllowMCP: true})
	if err != nil || !created.AllowMCP {
		t.Fatalf("create with MCP: %+v %v", created, err)
	}
}
