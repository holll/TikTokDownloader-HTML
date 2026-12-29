package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestServeArchiveDrainsRequestsAndJobs(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	entered, releaseRequest := make(chan struct{}), make(chan struct{})
	requestRelease := sync.OnceFunc(func() { close(releaseRequest) })
	defer requestRelease()
	jobCanceled, releaseJob := make(chan struct{}), make(chan struct{})
	jobRelease := sync.OnceFunc(func() { close(releaseJob) })
	defer jobRelease()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-releaseRequest
		w.WriteHeader(http.StatusNoContent)
	})}
	done := make(chan error, 1)
	go func() {
		done <- serveArchive(ctx, stop, srv, ln, func() {
			<-ctx.Done()
			close(jobCanceled)
			<-releaseJob
		}, 5*time.Second)
	}()
	response := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		r, err := client.Get("http://" + ln.Addr().String())
		if err == nil {
			_ = r.Body.Close()
			if r.StatusCode != http.StatusNoContent {
				err = errors.New(r.Status)
			}
		}
		response <- err
	}()
	select {
	case <-entered:
	case err := <-response:
		t.Fatalf("request did not reach handler: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	stop()
	select {
	case <-jobCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("job did not see cancellation")
	}
	select {
	case err := <-done:
		t.Fatalf("returned with active request and job: %v", err)
	default:
	}
	requestRelease()
	if err := <-response; err != nil {
		t.Fatalf("active request failed during shutdown: %v", err)
	}
	select {
	case err := <-done:
		t.Fatalf("returned before job finished: %v", err)
	default:
	}
	jobRelease()
	if err := <-done; err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestServeArchiveBoundsWaitingForJobs(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	release := make(chan struct{})
	defer close(release)
	stop()
	if err := serveArchive(ctx, stop, &http.Server{}, ln, func() { <-release }, 30*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v, want deadline exceeded", err)
	}
}
