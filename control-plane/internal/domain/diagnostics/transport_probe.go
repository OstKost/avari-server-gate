package diagnostics

import (
	"context"
	"crypto/tls"
	"net"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/qlog"
	"github.com/quic-go/quic-go/qlogwriter"
)

func probeUDP(ctx context.Context, addr string) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	if _, err := conn.Write([]byte{0}); err != nil {
		return err
	}
	_, err = conn.Read(make([]byte, 1))
	return err
}

// Observe the first response recognized by quic-go. No application streams
// are opened. QUIC replies are evidence of a listener, irrespective of TLS trust.
func probeQUIC(ctx context.Context, addr, sni string) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	trace := quicProbeTrace{response: make(chan string, 1)}
	done := make(chan error, 1)
	go func() {
		conn, err := quic.DialAddr(ctx, addr, &tls.Config{
			ServerName: sni, NextProtos: []string{"h3"}, MinVersion: tls.VersionTLS13,
		}, &quic.Config{
			Tracer: func(context.Context, bool, quic.ConnectionID) qlogwriter.Trace { return trace },
		})
		if err == nil {
			_ = conn.CloseWithError(0, "")
		}
		done <- err
	}()
	select {
	case class := <-trace.response:
		cancel()
		<-done
		return class, nil
	case err := <-done:
		select {
		case class := <-trace.response:
			return class, nil
		default:
			return "", err
		}
	}
}

type quicProbeTrace struct{ response chan string }

func (t quicProbeTrace) AddProducer() qlogwriter.Recorder { return t }
func (t quicProbeTrace) Close() error                     { return nil }

func (t quicProbeTrace) RecordEvent(event qlogwriter.Event) {
	packet, ok := event.(qlog.PacketReceived)
	if !ok {
		return
	}
	switch packet.Header.PacketType {
	case qlog.PacketTypeInitial, qlog.PacketTypeRetry, qlog.PacketTypeVersionNegotiation:
		select {
		case t.response <- "quic_" + string(packet.Header.PacketType):
		default:
		}
	}
}
