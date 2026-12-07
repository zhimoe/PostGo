package main

import (
	"context"
	"errors"

	"github.com/egoist/mygo"

	"postgo/internal/engine"
)

func (a *API) InvokeGRPC(ctx context.Context, input engine.GRPCOptions, descriptorPath string, output *mygo.Channel[engine.GRPCMessage]) (engine.GRPCResult, error) {
	if output == nil {
		return engine.GRPCResult{}, errors.New("gRPC 响应通道未打开")
	}
	var descriptor []byte
	if descriptorPath != "" {
		var err error
		descriptor, err = readTextFile(descriptorPath)
		if err != nil {
			return engine.GRPCResult{}, err
		}
		if len(descriptor) == 0 {
			return engine.GRPCResult{}, errors.New("描述符文件为空")
		}
	}
	return engine.InvokeGRPC(ctx, input, a.store.Settings(), descriptor, output.Send)
}
