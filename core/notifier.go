package core

import "sync"

type Notifier struct {
	mu   sync.Mutex
	wake chan struct{}
}

func NewNotifier() *Notifier {
	return &Notifier{wake: make(chan struct{})}
}

func (n *Notifier) Publish() {
	n.mu.Lock()
	defer n.mu.Unlock()
	close(n.wake)
	n.wake = make(chan struct{})
}

func (n *Notifier) Wait() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.wake
}
