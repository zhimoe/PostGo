package engine

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	reflection "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	"postgo/internal/model"
)

type GRPCOptions struct {
	Address  string      `json:"address"`
	Method   string      `json:"method"`
	JSON     string      `json:"json"`
	Metadata [][2]string `json:"metadata"`
}

type GRPCResult struct {
	Code       string `json:"code"`
	Message    string `json:"message,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

type GRPCMessage struct {
	JSON      string `json:"json"`
	Truncated bool   `json:"truncated,omitzero"`
}

const maxGRPCMessage = 4 << 20
const maxGRPCPreview = 256 << 10

// InvokeGRPC invokes a unary or server-streaming method, translating its payload
// through protobuf JSON. A file descriptor set takes precedence over reflection.
func InvokeGRPC(ctx context.Context, input GRPCOptions, settings model.Settings, descriptor []byte, receive func(GRPCMessage) error) (GRPCResult, error) {
	service, method, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(input.Method), "/"), "/")
	if !ok || !protoreflect.FullName(service).IsValid() || !protoreflect.Name(method).IsValid() {
		return GRPCResult{}, errors.New("请输入完整服务名和方法，例如 demo.Greeter/SayHello")
	}
	if len(input.JSON) > maxGRPCMessage {
		return GRPCResult{}, errors.New("gRPC 请求正文超过 4 MiB")
	}
	timeoutSec := settings.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()
	ctx, err := grpcContext(ctx, input.Metadata)
	if err != nil {
		return GRPCResult{}, err
	}
	address, transport, err := grpcAddress(input.Address, settings)
	if err != nil {
		return GRPCResult{}, err
	}
	conn, err := grpc.NewClient("passthrough:///"+address, grpc.WithTransportCredentials(transport),
		grpc.WithNoProxy(), grpc.WithDisableRetry(),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxGRPCMessage), grpc.MaxCallSendMsgSize(maxGRPCMessage)))
	if err != nil {
		return GRPCResult{}, err
	}
	defer conn.Close()
	var files *protoregistry.Files
	if len(descriptor) > 0 {
		var set descriptorpb.FileDescriptorSet
		if err := proto.Unmarshal(descriptor, &set); err != nil {
			return GRPCResult{}, fmt.Errorf("无法读取描述符：%w", err)
		}
		files, err = protodesc.NewFiles(&set)
	} else {
		files, err = grpcReflection(ctx, conn, service)
	}
	if err != nil {
		return GRPCResult{}, err
	}
	desc, err := files.FindDescriptorByName(protoreflect.FullName(service))
	serviceDesc, isService := desc.(protoreflect.ServiceDescriptor)
	if err != nil || !isService {
		return GRPCResult{}, errors.New("描述符中没有该服务")
	}
	methodDesc := serviceDesc.Methods().ByName(protoreflect.Name(method))
	if methodDesc == nil {
		return GRPCResult{}, errors.New("描述符中没有该方法")
	}
	if methodDesc.IsStreamingClient() {
		return GRPCResult{}, errors.New("请选择一元或服务端流式 gRPC 方法")
	}
	types := dynamicpb.NewTypes(files)
	request := dynamicpb.NewMessage(methodDesc.Input())
	body := strings.TrimSpace(input.JSON)
	if body == "" {
		body = "{}"
	}
	unmarshal := protojson.UnmarshalOptions{Resolver: types}
	if err := unmarshal.Unmarshal([]byte(body), request); err != nil {
		return GRPCResult{}, fmt.Errorf("gRPC 请求 JSON 与方法签名不符：%w", err)
	}
	marshal := protojson.MarshalOptions{Indent: "  ", Resolver: types}
	output := func(response proto.Message) error {
		value, err := marshal.Marshal(response)
		if err != nil {
			return err
		}
		end := len(value)
		if end > maxGRPCPreview {
			end = maxGRPCPreview
			for !utf8.RuneStart(value[end]) {
				end--
			}
		}
		return receive(GRPCMessage{JSON: string(value[:end]), Truncated: end != len(value)})
	}
	start := time.Now()
	route := "/" + service + "/" + method
	response := dynamicpb.NewMessage(methodDesc.Output())
	var receiveErr error
	guardedOutput := func(msg proto.Message) error {
		if err := output(msg); err != nil {
			receiveErr = err
			return err
		}
		return nil
	}
	if methodDesc.IsStreamingServer() {
		err = receiveGRPCStream(ctx, conn, route, request, response, guardedOutput)
	} else {
		err = conn.Invoke(ctx, route, request, response)
		if err == nil {
			err = guardedOutput(response)
		}
	}
	if receiveErr != nil {
		return GRPCResult{}, receiveErr
	}
	result := GRPCResult{Code: "OK", DurationMs: time.Since(start).Milliseconds()}
	if err != nil {
		code := status.Convert(err)
		result.Code, result.Message = code.Code().String(), code.Message()
	}
	return result, nil
}

func grpcAddress(raw string, settings model.Settings) (string, credentials.TransportCredentials, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return "", nil, errors.New("gRPC 地址应为 http 或 https 主机地址")
	}
	hostname, port := u.Hostname(), u.Port()
	switch u.Scheme {
	case "http":
		if port == "" {
			port = "80"
		}
		return net.JoinHostPort(hostname, port), insecure.NewCredentials(), nil
	case "https":
		if port == "" {
			port = "443"
		}
		config := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: !settings.VerifyTLS}
		for _, profile := range settings.TLSProfiles {
			origin, err := profileOrigin(profile)
			if err != nil {
				continue
			}
			if sameOrigin(u, origin) {
				config, err = profileTLS(profile, config)
				if err != nil {
					return "", nil, err
				}
				break
			}
		}
		return net.JoinHostPort(hostname, port), credentials.NewTLS(config), nil
	default:
		return "", nil, errors.New("gRPC 地址应为 http 或 https 主机地址")
	}
}

func grpcContext(ctx context.Context, headers [][2]string) (context.Context, error) {
	md := make(metadata.MD)
	for _, field := range headers {
		key, value := strings.ToLower(field[0]), field[1]
		if key == "" || strings.HasPrefix(key, "grpc-") ||
			strings.ContainsFunc(key, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
			}) {
			return nil, errors.New("gRPC Metadata 名称无效")
		}
		if strings.HasSuffix(key, "-bin") {
			decoded, err := base64.StdEncoding.DecodeString(value)
			if err != nil {
				return nil, fmt.Errorf("%s 需要 Base64 数据", key)
			}
			value = string(decoded)
		}
		md.Append(key, value)
	}
	return metadata.NewOutgoingContext(ctx, md), nil
}

func grpcReflection(ctx context.Context, conn *grpc.ClientConn, service string) (*protoregistry.Files, error) {
	set, err := reflectedFiles(ctx, conn, reflection.ServerReflection_ServerReflectionInfo_FullMethodName, service)
	if status.Code(err) == codes.Unimplemented {
		set, err = reflectedFiles(ctx, conn, "/grpc.reflection.v1alpha.ServerReflection/ServerReflectionInfo", service)
	}
	if err != nil {
		return nil, fmt.Errorf("服务反射失败，请选择描述符文件：%w", err)
	}
	return protodesc.NewFiles(set)
}

func reflectedFiles(ctx context.Context, conn *grpc.ClientConn, reflectionMethod, service string) (*descriptorpb.FileDescriptorSet, error) {
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ClientStreams: true, ServerStreams: true}, reflectionMethod)
	if err != nil {
		return nil, err
	}
	defer stream.CloseSend()
	fetch := func(req *reflection.ServerReflectionRequest) ([][]byte, error) {
		if err := stream.SendMsg(req); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		var reply reflection.ServerReflectionResponse
		if err := stream.RecvMsg(&reply); err != nil {
			return nil, err
		}
		if response := reply.GetFileDescriptorResponse(); response != nil {
			return response.FileDescriptorProto, nil
		}
		if errResp := reply.GetErrorResponse(); errResp != nil && errResp.GetErrorMessage() != "" {
			return nil, errors.New(errResp.GetErrorMessage())
		}
		return nil, errors.New("服务反射找不到方法，请检查服务名")
	}
	// The two reflection versions use the same field numbers for file queries.
	encoded, err := fetch(&reflection.ServerReflectionRequest{
		MessageRequest: &reflection.ServerReflectionRequest_FileContainingSymbol{FileContainingSymbol: service},
	})
	if err != nil {
		return nil, err
	}
	set := &descriptorpb.FileDescriptorSet{}
	seen := make(map[string]bool)
	var pending []string
	addRaw := func(rawFiles [][]byte) error {
		for _, raw := range rawFiles {
			file := new(descriptorpb.FileDescriptorProto)
			if err := proto.Unmarshal(raw, file); err != nil {
				return err
			}
			if !seen[file.GetName()] {
				seen[file.GetName()] = true
				set.File = append(set.File, file)
				for _, dep := range file.GetDependency() {
					if !seen[dep] {
						pending = append(pending, dep)
					}
				}
			}
		}
		return nil
	}
	if err := addRaw(encoded); err != nil {
		return nil, err
	}
	for len(pending) > 0 {
		dep := pending[0]
		pending = pending[1:]
		if seen[dep] {
			continue
		}
		depRaw, err := fetch(&reflection.ServerReflectionRequest{
			MessageRequest: &reflection.ServerReflectionRequest_FileByFilename{FileByFilename: dep},
		})
		if err != nil {
			return nil, err
		}
		if err := addRaw(depRaw); err != nil {
			return nil, err
		}
	}
	return set, nil
}
func receiveGRPCStream(ctx context.Context, conn *grpc.ClientConn, route string, request, response proto.Message, emit func(proto.Message) error) error {
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, route)
	if err != nil {
		return err
	}
	if err := stream.SendMsg(request); err != nil {
		return err
	}
	if err := stream.CloseSend(); err != nil {
		return err
	}
	for {
		proto.Reset(response)
		if err := stream.RecvMsg(response); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if err := emit(response); err != nil {
			return err
		}
	}
}
