package report

import (
	"runtime"
	"sync"
)

// slot is a file on its way through Each.
type slot[T any] struct {
	entry  Entry
	result T
	err    error
	done   chan struct{}
}

// Each decodes the files that are left on all processors and works on each of them, and takes the
// results one by one in the order of the report. A result is written over once it was taken, and a
// file once it was worked on. The first error in the order of the report ends it.
func Each[T any](r *Reader, work func(f *File, into *T) error, take func(result *T) error) error {
	workers := runtime.GOMAXPROCS(0)
	slots := 2 * workers
	free, todo, order := make(chan *slot[T], slots), make(chan *slot[T], slots), make(chan *slot[T], slots)
	for range slots {
		free <- &slot[T]{done: make(chan struct{}, 1)}
	}
	stop := make(chan struct{})
	var running sync.WaitGroup
	defer running.Wait()
	defer close(stop)
	running.Go(func() {
		defer close(order)
		defer close(todo)
		for {
			var s *slot[T]
			select {
			case s = <-free:
			case <-stop:
				return
			}
			var more bool
			if more, s.err = r.Next(&s.entry); s.err != nil {
				s.done <- struct{}{}
				order <- s
				return
			}
			if !more {
				return
			}
			todo <- s
			order <- s
		}
	})
	for range workers {
		running.Go(func() {
			var f File
			for s := range todo {
				if s.err = r.Decode(&s.entry, &f); s.err == nil {
					s.err = work(&f, &s.result)
				}
				s.done <- struct{}{}
			}
		})
	}
	for s := range order {
		if <-s.done; s.err != nil {
			return s.err
		}
		if err := take(&s.result); err != nil {
			return err
		}
		free <- s
	}
	return nil
}
