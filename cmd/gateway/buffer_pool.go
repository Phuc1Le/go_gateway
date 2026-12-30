package main

import "sync"

const bufferSize = 32 * 1024

type bufferPool struct {
	pool sync.Pool
}

func newBufferPool() *bufferPool {
	return &bufferPool{
		pool: sync.Pool{
			New: func() any {
				return new([bufferSize]byte)
			},
		},
	}
}

func (p *bufferPool) Get() []byte {
	buf := p.pool.Get().(*[bufferSize]byte)
	return buf[:]
}

func (p *bufferPool) Put(buf []byte) {
	p.pool.Put((*[bufferSize]byte)(buf))
}
