package proxmox

import (
	"context"
	"sync"
)

// maxCalls is how many calls to Proxmox may run at once, maxUserCalls how many
// of them for one user. Others wait for a free slot until the deadline of their
// request.
const (
	maxCalls     = 10
	maxUserCalls = 5
)

type userKey struct{}

// WithUser returns a context whose calls count against the limit of this user.
// Calls without a user, or with an empty one, share one limit.
func WithUser(ctx context.Context, user string) context.Context {
	return context.WithValue(ctx, userKey{}, user)
}

// limiter bounds the calls to Proxmox per user and over all users.
type limiter struct {
	all   chan struct{}
	mu    sync.Mutex
	users map[string]*userSlots
}

// userSlots exists as long as a call of the user runs or waits.
type userSlots struct {
	slots chan struct{}
	calls int
}

func newLimiter() *limiter {
	return &limiter{all: make(chan struct{}, maxCalls), users: map[string]*userSlots{}}
}

// acquire waits for a slot of the user in ctx, then for a shared one, so a user
// at the limit holds no slot that others could take. The caller must call
// release when there is no error.
func (l *limiter) acquire(ctx context.Context) (release func(), err error) {
	user, _ := ctx.Value(userKey{}).(string)
	u := l.join(user)
	select {
	case u.slots <- struct{}{}:
	case <-ctx.Done():
		l.leave(user, u)
		return nil, ctx.Err()
	}
	select {
	case l.all <- struct{}{}:
	case <-ctx.Done():
		<-u.slots
		l.leave(user, u)
		return nil, ctx.Err()
	}
	return func() {
		<-l.all
		<-u.slots
		l.leave(user, u)
	}, nil
}

func (l *limiter) join(user string) *userSlots {
	l.mu.Lock()
	defer l.mu.Unlock()
	u, ok := l.users[user]
	if !ok {
		u = &userSlots{slots: make(chan struct{}, maxUserCalls)}
		l.users[user] = u
	}
	u.calls++
	return u
}

func (l *limiter) leave(user string, u *userSlots) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if u.calls--; u.calls == 0 {
		delete(l.users, user)
	}
}
