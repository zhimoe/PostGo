package engine

import (
	"context"
	"net"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc"
	health "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"

	"postgo/internal/model"
)

type healthFixture struct {
	health.UnimplementedHealthServer
	t *testing.T
}

func (s healthFixture) Check(ctx context.Context, req *health.HealthCheckRequest) (*health.HealthCheckResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if req.Service != "test" || !slices.Equal(md.Get("x-fixture-bin"), []string{"abc"}) {
		s.t.Error("gRPC changed the JSON or metadata")
	}
	return &health.HealthCheckResponse{Status: health.HealthCheckResponse_SERVING}, nil
}

func (s healthFixture) Watch(_ *health.HealthCheckRequest, stream grpc.ServerStreamingServer[health.HealthCheckResponse]) error {
	for _, status := range []health.HealthCheckResponse_ServingStatus{health.HealthCheckResponse_SERVING, health.HealthCheckResponse_NOT_SERVING} {
		if err := stream.Send(&health.HealthCheckResponse{Status: status}); err != nil {
			return err
		}
	}
	return nil
}

func TestGRPCReflectionAndDescriptorServerStream(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	health.RegisterHealthServer(server, healthFixture{t: t})
	reflection.Register(server)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	address := "http://" + listener.Addr().String()
	settings := model.Settings{TimeoutSec: 4}
	var seen []string
	receive := func(message GRPCMessage) error {
		seen = append(seen, message.JSON)
		return nil
	}
	input := GRPCOptions{Address: address, Method: "/grpc.health.v1.Health/Check", JSON: `{"service":"test"}`,
		Metadata: [][2]string{{"X-Fixture-Bin", "YWJj"}}}
	unary, err := InvokeGRPC(t.Context(), input, settings, nil, receive)
	if err != nil || unary.Code != "OK" || len(seen) != 1 || !strings.Contains(seen[0], `"SERVING"`) {
		t.Fatalf("unary result = %+v, messages = %v, error = %v", unary, seen, err)
	}
	descriptor, err := proto.Marshal(&descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{
		protodesc.ToFileDescriptorProto(health.File_grpc_health_v1_health_proto),
	}})
	if err != nil {
		t.Fatal(err)
	}
	seen = nil
	input.Method, input.JSON = "grpc.health.v1.Health/Watch", "{}"
	stream, err := InvokeGRPC(t.Context(), input, settings, descriptor, receive)
	if err != nil || stream.Code != "OK" || len(seen) != 2 ||
		!strings.Contains(seen[0], `"SERVING"`) || !strings.Contains(seen[1], `"NOT_SERVING"`) {
		t.Fatalf("stream result = %+v, messages = %v, error = %v", stream, seen, err)
	}
}
