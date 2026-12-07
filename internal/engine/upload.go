package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
)

const maxTemplateFile = 32 << 20

type segment struct {
	data []byte
	path string
}

type upload struct {
	segments    []segment
	contentType string
}

// open returns a replayable streaming request body and exact length. All file
// references are checked before any bytes are sent.
func (u upload) open(ctx context.Context) (io.ReadCloser, int64, error) {
	if len(u.segments) == 0 {
		return nil, 0, nil
	}
	var readers []io.Reader
	body := &uploadReader{}
	var length int64
	for _, segment := range u.segments {
		if err := ctx.Err(); err != nil {
			body.Close()
			return nil, 0, err
		}
		if segment.path == "" {
			readers = append(readers, bytes.NewReader(segment.data))
			length += int64(len(segment.data))
			continue
		}
		file, size, err := openRegular(segment.path)
		if err != nil {
			body.Close()
			return nil, 0, err
		}
		body.files = append(body.files, file)
		readers = append(readers, io.NewSectionReader(file, 0, size))
		length += size
	}
	body.Reader = io.MultiReader(readers...)
	return body, length, nil
}

type uploadReader struct {
	io.Reader
	files []*os.File
}

func (r *uploadReader) Close() error {
	var err error
	for _, file := range r.files {
		err = errors.Join(err, file.Close())
	}
	return err
}

func openRegular(path string) (*os.File, int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, fmt.Errorf("检查请求体文件 %q：%w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("请求体必须引用普通文件：%q", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("打开请求体文件 %q：%w", path, err)
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, 0, fmt.Errorf("请求体必须引用普通文件：%q", path)
	}
	return file, info.Size(), nil
}

func readTemplateFile(ctx context.Context, path string) ([]byte, error) {
	file, size, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if size > maxTemplateFile {
		return nil, fmt.Errorf("需要转换的请求体文件超过 32 MB：%q", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxTemplateFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxTemplateFile {
		return nil, fmt.Errorf("需要转换的请求体文件超过 32 MB：%q", path)
	}
	return data, ctx.Err()
}

type multipartUpload struct {
	upload
	buffer bytes.Buffer
	writer *multipart.Writer
}

func newMultipartUpload() *multipartUpload {
	u := &multipartUpload{}
	u.writer = multipart.NewWriter(&u.buffer)
	u.contentType = u.writer.FormDataContentType()
	return u
}

func (u *multipartUpload) flush() {
	if u.buffer.Len() != 0 {
		u.segments = append(u.segments, segment{data: bytes.Clone(u.buffer.Bytes())})
		u.buffer.Reset()
	}
}

func (u *multipartUpload) field(key, value, kind string) error {
	switch kind {
	case "file", "file-text":
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("form-data 字段 %q 没有选择文件", key)
		}
		if kind == "file" {
			if _, err := u.writer.CreateFormFile(key, filepath.Base(value)); err != nil {
				return err
			}
		} else {
			if _, err := u.writer.CreatePart(textproto.MIMEHeader{"Content-Disposition": {"form-data; name=" + quoteMultipart(key)}}); err != nil {
				return err
			}
		}
		u.flush()
		u.segments = append(u.segments, segment{path: value})
		return nil
	default:
		return u.writer.WriteField(key, value)
	}
}

func quoteMultipart(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\r", "%0D", "\n", "%0A")
	return "\"" + replacer.Replace(value) + "\""
}
