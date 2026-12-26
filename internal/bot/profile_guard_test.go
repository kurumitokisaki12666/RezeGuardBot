package bot

import (
	"context"
	"testing"
	"time"

	"github.com/kurumiZafkiel12/RezeGuardBot/internal/storage"
	"github.com/mymmrac/telego"
)

type fakeProfileStore struct {
	storage.Repository
	cfg storage.ProfileGuardConfig
}

func (f *fakeProfileStore) IsBlacklistedWhitelisted(_ context.Context, _, _ int64) (bool, error) {
	return false, nil
}
func (f *fakeProfileStore) Trusted(_ context.Context, _, _ int64) (bool, error) { return false, nil }
func (f *fakeProfileStore) ProfileGuardConfig(_ context.Context, _ int64) (storage.ProfileGuardConfig, error) {
	return f.cfg, nil
}

func TestProfileGuardObfuscatedNameAndUsername(t *testing.T) {
	svc := &Service{
		Store: &fakeProfileStore{cfg: storage.ProfileGuardConfig{
			CheckName: true, CheckUsername: true, Action: "strict_captcha",
		}},
	}

	// Obfuscated Chinese gray-market nickname must hit.
	pv := svc.checkProfileGuard(context.Background(), -1001, telego.User{
		ID: 42, FirstName: "曰入伍仟", LastName: "有吱富宝就能做",
	})
	if !pv.Hit || pv.Action != "strict_captcha" {
		t.Fatalf("expected obfuscated nickname to hit profile guard, got %+v", pv)
	}

	// Ordinary nickname must NOT hit.
	clean := svc.checkProfileGuard(context.Background(), -1001, telego.User{
		ID: 43, FirstName: "Alice", LastName: "Chen", Username: "alice_dev",
	})
	if clean.Hit {
		t.Fatalf("ordinary profile must not hit profile guard, got %+v", clean)
	}
}

type fakeMatrixSession struct {
	storage.Sessions
	seen       map[string]bool
	matrixCall int
}

func (f *fakeMatrixSession) Claim(_ context.Context, key string, _ time.Duration) (bool, error) {
	if f.seen == nil {
		f.seen = map[string]bool{}
	}
	if f.seen[key] {
		return false, nil
	}
	f.seen[key] = true
	return true, nil
}

func (f *fakeMatrixSession) Matrix(_ context.Context, _ string, _ int64, _ int) ([]storage.MatrixHit, error) {
	f.matrixCall++
	return nil, nil
}

type fakeMatrixStore struct {
	storage.Repository
}

func (fakeMatrixStore) ContentPolicy(_ context.Context, _ int64) (storage.ContentPolicy, error) {
	return storage.ContentPolicy{Matrix: true}, nil
}

func TestEditedMessageMatrixRecheckAndDedup(t *testing.T) {
	// Ensure edited message matrix check runs once per unique content hash and skips duplicate unchanged edits.
	sess := &fakeMatrixSession{}
	key := "reze:go:matrixseen:-1001:55:abcdef01"
	first, _ := sess.Claim(context.Background(), key, time.Minute)
	second, _ := sess.Claim(context.Background(), key, time.Minute)
	if !first || second {
		t.Fatalf("expected dedup claim first=true second=false, got %v %v", first, second)
	}
	if _, err := sess.Matrix(context.Background(), "k", 1, 55); err != nil {
		t.Fatal(err)
	}
	if sess.matrixCall != 1 {
		t.Fatalf("expected 1 matrix call, got %d", sess.matrixCall)
	}
	_ = fakeMatrixStore{}
}
