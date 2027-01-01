package request

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"
)

// BodyFormat names the option that supplied a request body.
type BodyFormat string

const (
	FormBody      BodyFormat = "form"
	MultipartBody BodyFormat = "multipart"
	JSONBody      BodyFormat = "json"
)

// allowedBodies lists the supported methods and the body formats each accepts.
var allowedBodies = map[string][]BodyFormat{
	http.MethodGet:    nil,
	http.MethodPost:   {FormBody, MultipartBody, JSONBody},
	http.MethodPut:    {JSONBody},
	http.MethodPatch:  {FormBody, JSONBody},
	http.MethodDelete: {FormBody},
}

// Body is an encoded request body.
type Body struct {
	Format      BodyFormat
	ContentType string
	Data        []byte
	Fields      []Field // The source fields; empty for JSON.
}

// BodyInput holds the body options from the command line.
type BodyInput struct {
	Form      []string
	Multipart []string
	JSONFile  *string // nil when the option was not given.
}

// ParseMethod returns the method in upper case if it is supported.
func ParseMethod(raw string) (string, error) {
	method := strings.ToUpper(raw)
	if _, ok := allowedBodies[method]; !ok {
		return "", fmt.Errorf("unsupported method %q: use GET, POST, PUT, PATCH, or DELETE", raw)
	}
	return method, nil
}

// buildBody encodes the body for a method returned by ParseMethod. It returns
// nil when no body option was given.
func buildBody(method string, in BodyInput) (*Body, error) {
	format, err := chooseFormat(in)
	if err != nil || format == "" {
		return nil, err
	}
	if err := checkFormat(method, format); err != nil {
		return nil, err
	}

	switch format {
	case FormBody:
		return newFormBody(in.Form)
	case MultipartBody:
		return newMultipartBody(in.Multipart)
	default:
		return newJSONBody(*in.JSONFile)
	}
}

// chooseFormat returns the format in use, or "" when there is no body.
func chooseFormat(in BodyInput) (BodyFormat, error) {
	var formats []BodyFormat
	if len(in.Form) > 0 {
		formats = append(formats, FormBody)
	}
	if len(in.Multipart) > 0 {
		formats = append(formats, MultipartBody)
	}
	if in.JSONFile != nil {
		formats = append(formats, JSONBody)
	}
	switch len(formats) {
	case 0:
		return "", nil
	case 1:
		return formats[0], nil
	default:
		return "", errors.New("use only one of --form, --multipart, and --json-file")
	}
}

func checkFormat(method string, format BodyFormat) error {
	allowed := allowedBodies[method]
	for _, f := range allowed {
		if f == format {
			return nil
		}
	}
	if len(allowed) == 0 {
		return fmt.Errorf("%s requests cannot have a body", method)
	}
	return fmt.Errorf("%s requests do not support a %s body", method, format)
}

func newFormBody(args []string) (*Body, error) {
	fields, err := ParseFields(args)
	if err != nil {
		return nil, err
	}
	return &Body{
		Format:      FormBody,
		ContentType: "application/x-www-form-urlencoded",
		Data:        []byte(encodeFields(fields)),
		Fields:      fields,
	}, nil
}

func newMultipartBody(args []string) (*Body, error) {
	fields, err := ParseFields(args)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range fields {
		if err := w.WriteField(f.Key, f.Value); err != nil {
			return nil, fmt.Errorf("encode multipart field %q: %w", f.Key, err)
		}
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("encode multipart body: %w", err)
	}
	return &Body{
		Format:      MultipartBody,
		ContentType: w.FormDataContentType(),
		Data:        buf.Bytes(),
		Fields:      fields,
	}, nil
}

// newJSONBody validates the file and keeps its bytes unchanged.
func newJSONBody(path string) (*Body, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read JSON file: %w", err)
	}
	// PowerShell 5.1 writes a byte order mark, or UTF-16, by default.
	if !utf8.Valid(data) || bytes.HasPrefix(data, []byte("\uFEFF")) {
		return nil, fmt.Errorf("invalid JSON file %q: save it as UTF-8 without a byte order mark", path)
	}
	var value json.RawMessage
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("invalid JSON file %q: %w", path, err)
	}
	return &Body{Format: JSONBody, ContentType: "application/json", Data: data}, nil
}
