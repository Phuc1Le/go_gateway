package main

type Limiter interface {
	TryAcquire() (release func(), ok bool)
}

type ChannelLimiter struct {
	permits chan struct{}
}

func NewChannelLimiter(limit int) *ChannelLimiter {
	return &ChannelLimiter{
		permits: make(chan struct{}, limit),
	}
}
func (l *ChannelLimiter) TryAcquire() (func(), bool) {
	select {
	case l.permits <- struct{}{}:
		return func() {
			<-l.permits
		}, true

	default:
		return nil, false
	}
}
