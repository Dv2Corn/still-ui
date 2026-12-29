package xray

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/util/common"

	"github.com/xtls/xray-core/common/platform"
	"github.com/xtls/xray-core/infra/conf"
)

const (
	// A session ID travels in a path segment, a header, a cookie or a query value.
	maxXHTTPSessionIDLength = 1024
	maxUDPHopPorts          = 65536
	maxStreamMasks          = 16
	maxCertFileBytes        = 1 << 20
)

// CheckStreamBuildCost refuses stream settings that conf.Build(), which runs in the panel
// process, would expand without bound; settings the core cannot decode are left to it.
func CheckStreamBuildCost(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	stream := new(conf.StreamConfig)
	if json.Unmarshal(raw, stream) != nil {
		return nil
	}
	return checkStreamBuildCost(stream)
}

func checkStreamBuildCost(stream *conf.StreamConfig) error {
	masks, hopPorts := 0, 0
	return walkStreams(stream, func(s *conf.StreamConfig, xhttp *conf.SplitHTTPConfig) error {
		if xhttp != nil {
			if length := xhttp.SessionIDLength; length.From < 0 || length.To > maxXHTTPSessionIDLength {
				return common.NewErrorf("xhttp sessionIDLength %s is outside 0-%d", length.String(), maxXHTTPSessionIDLength)
			}
		}
		if s.FinalMask == nil {
			return nil
		}
		// Every mask costs a build, and an xmc one an RSA key derivation.
		if masks += len(s.FinalMask.Tcp) + len(s.FinalMask.Udp); masks > maxStreamMasks {
			return common.NewErrorf("finalmask lists more than %d masks", maxStreamMasks)
		}
		for _, mask := range s.FinalMask.Udp {
			if !strings.EqualFold(mask.Type, "udphop") || mask.Settings == nil {
				continue
			}
			hop := new(conf.UDPHop)
			if json.Unmarshal(*mask.Settings, hop) != nil {
				continue
			}
			for _, r := range hop.RemotePorts.Range {
				// A bare number skips the core's range check, and its uint32 loop never ends on the largest.
				if r.To > 65535 {
					return common.NewErrorf("udphop remotePorts names port %d", r.To)
				}
				if r.From <= r.To {
					hopPorts += int(r.To-r.From) + 1
				}
				if hopPorts > maxUDPHopPorts {
					return common.NewErrorf("udphop remotePorts names more than %d ports", maxUDPHopPorts)
				}
			}
		}
		return nil
	})
}

// CountXMCMasks counts the xmc tcp masks of a stream, nested download streams included:
// each costs the core a fresh RSA key on every build.
func CountXMCMasks(raw []byte) int {
	stream := new(conf.StreamConfig)
	if len(raw) == 0 || json.Unmarshal(raw, stream) != nil {
		return 0
	}
	count := 0
	_ = walkStreams(stream, func(s *conf.StreamConfig, _ *conf.SplitHTTPConfig) error {
		if s.FinalMask != nil {
			for _, mask := range s.FinalMask.Tcp {
				if strings.EqualFold(mask.Type, "xmc") {
					count++
				}
			}
		}
		return nil
	})
	return count
}

// walkStreams visits stream and the download streams nested in its xhttp settings, with the
// xhttp settings the core builds: xhttpSettings over splithttpSettings, "extra" over both.
// CheckXhttpH2Params decodes an inbound's h2Params the way its listener does. The listener does
// so only on start, where a failure takes every inbound down; an h3-only one never reads them.
func CheckXhttpH2Params(raw []byte) error {
	stream := new(conf.StreamConfig)
	if len(raw) == 0 || json.Unmarshal(raw, stream) != nil || stream.Network == nil {
		return nil
	}
	if network := strings.ToLower(string(*stream.Network)); network != "xhttp" && network != "splithttp" {
		return nil
	}
	xhttp := effectiveXhttp(stream)
	if xhttp == nil || len(xhttp.H2Params) == 0 {
		return nil
	}
	if tls := stream.TLSSettings; strings.EqualFold(stream.Security, "tls") && tls != nil &&
		tls.ALPN != nil && slices.Equal(*tls.ALPN, conf.StringList{"h3"}) {
		return nil
	}
	if err := json.Unmarshal(xhttp.H2Params, new(http.HTTP2Config)); err != nil {
		return common.NewErrorf("xhttp h2Params: %v", err)
	}
	return nil
}

// effectiveXhttp is the XHTTP block the core runs: "extra", when present, replaces the rest.
func effectiveXhttp(stream *conf.StreamConfig) *conf.SplitHTTPConfig {
	xhttp := stream.XHTTPSettings
	if xhttp == nil {
		xhttp = stream.SplitHTTPSettings
	}
	if xhttp != nil && xhttp.Extra != nil {
		extra := new(conf.SplitHTTPConfig)
		if json.Unmarshal(xhttp.Extra, extra) != nil {
			return nil
		}
		return extra
	}
	return xhttp
}

func walkStreams(stream *conf.StreamConfig, visit func(*conf.StreamConfig, *conf.SplitHTTPConfig) error) error {
	for stream != nil {
		xhttp := effectiveXhttp(stream)
		if err := visit(stream, xhttp); err != nil {
			return err
		}
		stream = nil
		if xhttp != nil {
			stream = xhttp.DownloadSettings
		}
	}
	return nil
}

// CheckConfigCertFiles refuses a certificateFile or keyFile, at any depth and in any key
// case, that is not a bounded regular file: the core reads it whole inside the panel.
func CheckConfigCertFiles(raw []byte) error {
	return scanCertFiles(raw, func(path string) error {
		if !filepath.IsAbs(path) {
			path = platform.GetCertLocation(path)
		}
		return CheckCertFile(path)
	})
}

// CheckInboundCertFiles retains the recursive guard while using the hosting core's paths.
func CheckInboundCertFiles(raw []byte) error {
	return scanCertFiles(raw, func(path string) error {
		path, err := inboundTLSFilePath(path)
		if err != nil {
			return errors.New("inbound TLS path cannot be resolved on this host")
		}
		if err := CheckCertFile(path); err != nil {
			return errors.New("inbound TLS credential must be a nonempty, bounded regular file")
		}
		return nil
	})
}

func scanCertFiles(raw []byte, check func(string) error) error {
	if len(raw) == 0 {
		return nil
	}
	// Numbers stay text: the core's structs take a 1e400 that a float64 refuses, and a
	// config this check cannot read must not pass it.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return common.NewErrorf("cannot read the config to check its certificate files: %v", err)
	}
	return checkCertFileKeys(decoded, check)
}

func checkCertFileKeys(v any, check func(string) error) error {
	switch v := v.(type) {
	case map[string]any:
		for key, child := range v {
			if path, ok := child.(string); ok && path != "" && (strings.EqualFold(key, "certificateFile") || strings.EqualFold(key, "keyFile")) {
				if err := check(path); err != nil {
					return err
				}
			}
			if err := checkCertFileKeys(child, check); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range v {
			if err := checkCertFileKeys(child, check); err != nil {
				return err
			}
		}
	}
	return nil
}

var errInvalidTLSFile = errors.New("expected a nonempty, bounded regular file")

// resolveTLSFile follows the configured renewal link (often live/ to archive/)
// once per read, then confines the lookup and open to the target's directory.
// The caller owns the returned root.
func resolveTLSFile(path string) (*os.Root, string, error) {
	if path == "" {
		return nil, "", fs.ErrNotExist
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, "", err
	}
	dir, name := filepath.Split(resolved)
	if name == "." || !filepath.IsLocal(name) {
		return nil, "", errInvalidTLSFile
	}
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "", err
	}
	info, err := root.Lstat(name)
	if err != nil || !boundedCertFile(info) {
		root.Close()
		if err != nil {
			return nil, "", err
		}
		return nil, "", errInvalidTLSFile
	}
	return root, name, nil
}

// CheckCertFile refuses a path that exists but is a device, FIFO or oversized file; a
// missing one is left to the reader, whose open fails at once.
func CheckCertFile(path string) error {
	root, _, err := resolveTLSFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return common.NewErrorf("certificate file %q must be a regular file of at most %d bytes", path, maxCertFileBytes)
	}
	return root.Close()
}

// ReadInboundTLSFile resolves a TLS credential as Xray does, with bounded reads
// and errors that omit the configured path and underlying filesystem details.
func ReadInboundTLSFile(path string) ([]byte, error) {
	path, err := inboundTLSFilePath(path)
	if err != nil {
		return nil, errors.New("file path cannot be resolved on this host")
	}
	return readInboundTLSFile(path)
}

// ReadPanelTLSFile reads a credential relative to the panel's working directory
// when the configured path is relative, as required by native listeners.
func ReadPanelTLSFile(path string) ([]byte, error) {
	return readInboundTLSFile(path)
}

func readInboundTLSFile(path string) ([]byte, error) {
	root, name, err := resolveTLSFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, errors.New("file is missing on this host")
	case errors.Is(err, errInvalidTLSFile):
		return nil, errInvalidTLSFile
	case err != nil:
		return nil, errors.New("file is unreadable on this host")
	}
	defer root.Close()
	file, err := openInboundTLSFile(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("file is missing on this host")
	}
	if err != nil {
		return nil, errors.New("file is unreadable on this host")
	}
	defer file.Close()
	// Check the opened file as well, since a renewal may have replaced the name.
	info, err := file.Stat()
	if err != nil || !boundedCertFile(info) {
		return nil, errInvalidTLSFile
	}
	pem, err := io.ReadAll(io.LimitReader(file, maxCertFileBytes+1))
	if err != nil {
		return nil, errors.New("file is unreadable on this host")
	}
	if len(pem) == 0 || len(pem) > maxCertFileBytes {
		return nil, errInvalidTLSFile
	}
	return pem, nil
}

// BoundedInboundTLSContent applies the same per-credential limit to inline PEM.
func BoundedInboundTLSContent(content string) ([]byte, error) {
	if len(content) > maxCertFileBytes {
		return nil, errors.New("inline TLS credential exceeds the size limit")
	}
	return []byte(content), nil
}

// inboundTLSFilePath matches the executable and environment used by the
// spawned Xray process, including installs that symlink the executable.
func inboundTLSFilePath(path string) (string, error) {
	if path == "" || filepath.IsAbs(path) {
		return path, nil
	}
	dir := platform.NewEnvFlag(platform.CertLocation).GetValue(func() string {
		bin := GetBinaryPath()
		if resolved, err := filepath.EvalSymlinks(bin); err == nil {
			bin = resolved
		}
		return filepath.Dir(bin)
	})
	return filepath.Abs(filepath.Join(dir, path))
}

func boundedCertFile(info fs.FileInfo) bool {
	// procfs nodes such as /proc/kmsg report a regular file of size 0.
	return info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= maxCertFileBytes
}

// checkUntrustedBuildInput runs before every in-process conf.Build(): inbounds arrive from
// node pushes and outbounds from third-party subscriptions.
func checkUntrustedBuildInput(stream *conf.StreamConfig, raw []byte) error {
	if err := checkStreamBuildCost(stream); err != nil {
		return err
	}
	return CheckConfigCertFiles(raw)
}
