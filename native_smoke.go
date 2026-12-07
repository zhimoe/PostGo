//go:build postgo_smoke

package main

import (
	"context"
	"net"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/automation"
	"github.com/zalando/go-keyring"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
)

func init() {
	appName = "PostGo Native Smoke"
	keyring.MockInit()
	mygo.BindAs("NativeSmoke", nativeSmokeControls{})
}

type nativeSmokeControls struct{}

func (nativeSmokeControls) Close(ctx context.Context) {
	if win := mygo.CallerWindow(ctx); win != nil {
		go win.Close()
	}
}

func (nativeSmokeControls) GRPCFixture() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	server := grpc.NewServer()
	healthpb.RegisterHealthServer(server, health.NewServer())
	reflection.Register(server)
	go func() { _ = server.Serve(listener) }()
	return "http://" + listener.Addr().String(), nil
}
