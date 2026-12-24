// Package limit bounds how many calls to a data source run at once.
package limit

import (
	"context"
	"sync"
)

// MaxCalls is how many calls to one source may run at once, MaxUserCalls how
// many of them for one user. Others wait for a free slot until the deadline of
// their request.
const (
	MaxCalls     = 10
	MaxUserCalls = 5
)

type userKey struct{}

// WithUser returns a context whose calls count against the limit of this user.
// Calls without a user, or with an empty one, share one limit.
func WithUser(ctx context.Context, user string) context.Context {
	return context.WithValue(ctx, userKey{}, user)
}

// Limiter bounds the calls per user and over all users.
type Limiter struct {
	all   chan struct{}
	mu    sync.Mutex
	users map[string]*userSlots
}

// userSlots exists as long as a call of the user runs or waits.
type userSlots struct {
	slots chan struct{}
	calls int
}

// New returns a Limiter.
func New() *Limiter {
	return &Limiter{all: make(chan struct{}, MaxCalls), users: map[string]*userSlots{}}
}

// Acquire waits for a slot of the user in ctx, then for a shared one, so a user
// at the limit holds no slot that others could take. The caller must call
// release when there is no error.
func (l *Limiter) Acquire(ctx context.Context) (release func(), err error) {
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

func (l *Limiter) join(user string) *userSlots {
	l.mu.Lock()
	defer l.mu.Unlock()
	u, ok := l.users[user]
	if !ok {
		u = &userSlots{slots: make(chan struct{}, MaxUserCalls)}
		l.users[user] = u
	}
	u.calls++
	return u
}

func (l *Limiter) leave(user string, u *userSlots) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if u.calls--; u.calls == 0 {
		delete(l.users, user)
	}
}

// Idle reports whether no call runs or waits.
func (l *Limiter) Idle() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.all) == 0 && len(l.users) == 0
}
