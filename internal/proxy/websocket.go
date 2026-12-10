package proxy

import (
	"bufio"
	"context"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

// DialContextFunc dials an upstream TCP stream (injectable for sandboxed tests).
type DialContextFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// WebSocketProxy tunnels HTTP/1.1 WebSocket upgrades bidirectionally to site upstreams.
type WebSocketProxy struct {
	dial   DialContextFunc
	logger *slog.Logger
}

// NewWebSocketProxy constructs a WebSocketProxy with an optional custom dialer.
func NewWebSocketProxy(dial DialContextFunc, logger *slog.Logger) *WebSocketProxy {
	if dial == nil {
		dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		dial = dialer.DialContext
	}
	return &WebSocketProxy{
		dial:   dial,
		logger: logger,
	}
}

// Forward upgrades and splices a client WebSocket connection to route's upstream.
func (ws *WebSocketProxy) Forward(w http.ResponseWriter, r *http.Request, route *SiteRoute, clientIP, scheme string) {
	reqPath := r.URL.EscapedPath()
	if reqPath == "" {
		reqPath = r.URL.Path
	}
	ws.ForwardUpstream(w, r, route.Config.Domain, route.NextUpstream(), reqPath, clientIP, scheme)
}

// webSocketGUID is the RFC 6455 key-derivation GUID.
const webSocketGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// webSocketAccept returns the Sec-WebSocket-Accept value a server must send for key (RFC 6455 section 4.2.2).
func webSocketAccept(key string) string {
	sum := sha1.Sum([]byte(key + webSocketGUID))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// ForwardUpstream upgrades and splices a client WebSocket connection to upstreamBase using reqPath.
//
// After a 101 response the connection becomes an opaque byte pipe to the backend, outside every route, auth, and
// WAF check. So the handshake must be a real one: the client must send a Sec-WebSocket-Key and the backend must
// answer with the matching Sec-WebSocket-Accept. A backend that answers 101 to anything else (or an attacker
// controlling its response) would otherwise turn the tunnel into raw HTTP access to the backend.
func (ws *WebSocketProxy) ForwardUpstream(w http.ResponseWriter, r *http.Request, domain, upstreamBase, reqPath, clientIP, scheme string) {
	wsKey := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if decoded, err := base64.StdEncoding.DecodeString(wsKey); err != nil || len(decoded) != 16 {
		http.Error(w, "invalid WebSocket handshake", http.StatusBadRequest)
		return
	}
	wsURL, err := WebSocketUpstreamURL(upstreamBase, reqPath, r.URL.RawQuery)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}

	dialAddr := wsURL.Host
	if wsURL.Port() == "" {
		if wsURL.Scheme == "wss" {
			dialAddr = net.JoinHostPort(wsURL.Hostname(), "443")
		} else {
			dialAddr = net.JoinHostPort(wsURL.Hostname(), "80")
		}
	}

	dialCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	upConn, err := ws.dial(dialCtx, "tcp", dialAddr)
	if err != nil {
		if ws.logger != nil {
			ws.logger.Warn("websocket upstream unavailable", "path", r.URL.Path, "site", domain, "error", err)
		}
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	if wsURL.Scheme == "wss" {
		tlsConn := tls.Client(upConn, &tls.Config{
			ServerName: wsURL.Hostname(),
			MinVersion: tls.VersionTLS12,
		})
		if hsErr := tlsConn.HandshakeContext(dialCtx); hsErr != nil {
			_ = upConn.Close()
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
			return
		}
		upConn = tlsConn
	}
	defer upConn.Close()

	// Construct HTTP/1.1 Upgrade request for upstream
	targetURI := wsURL.EscapedPath()
	if targetURI == "" {
		targetURI = "/"
	}
	if wsURL.RawQuery != "" {
		targetURI += "?" + wsURL.RawQuery
	}

	fwdHeaders := webSocketForwardHeaders(r.Header, r.Host, clientIP, scheme, verifiedHeaders(r.Context()))
	upReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "http://"+wsURL.Host+targetURI, nil)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	upReq.Header = fwdHeaders
	upReq.Host = wsURL.Host

	if err := upReq.Write(upConn); err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}

	upBuf := bufio.NewReader(upConn)
	upResp, err := http.ReadResponse(upBuf, upReq)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	if upResp.StatusCode != http.StatusSwitchingProtocols {
		defer upResp.Body.Close()
		connOpts := connectionOptions(upResp.Header)
		for k, vals := range upResp.Header {
			if isHopByHopCanonical(k) || k == "Alt-Svc" || k == "Strict-Transport-Security" {
				continue
			}
			if _, customHop := connOpts[strings.ToLower(k)]; customHop {
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(upResp.StatusCode)
		_, _ = io.Copy(w, upResp.Body)
		return
	}
	if got := strings.TrimSpace(upResp.Header.Get("Sec-WebSocket-Accept")); got != webSocketAccept(wsKey) {
		_ = upResp.Body.Close()
		if ws.logger != nil {
			ws.logger.Warn("websocket upstream answered 101 without a valid Sec-WebSocket-Accept; refusing to tunnel", "path", r.URL.Path, "site", domain)
		}
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}

	rc := http.NewResponseController(w)
	clientConn, clientBuf, err := rc.Hijack()
	if err != nil {
		http.Error(w, "websocket hijack unsupported", http.StatusInternalServerError)
		return
	}
	defer clientConn.Close()

	// Write upstream 101 Switching Protocols response back to client
	var respHead string
	respHead = fmt.Sprintf("HTTP/1.1 101 Switching Protocols\r\n")
	if _, err := io.WriteString(clientConn, respHead); err != nil {
		return
	}
	if err := upResp.Header.Write(clientConn); err != nil {
		return
	}
	if _, err := io.WriteString(clientConn, "\r\n"); err != nil {
		return
	}

	// Flush any already-buffered bytes from both sides before bidirectional splice
	if upBuf.Buffered() > 0 {
		buffered := make([]byte, upBuf.Buffered())
		_, _ = io.ReadFull(upBuf, buffered)
		if _, err := clientConn.Write(buffered); err != nil {
			return
		}
	}
	if clientBuf != nil && clientBuf.Reader.Buffered() > 0 {
		buffered := make([]byte, clientBuf.Reader.Buffered())
		_, _ = io.ReadFull(clientBuf.Reader, buffered)
		if _, err := upConn.Write(buffered); err != nil {
			return
		}
	}

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upConn, clientConn)
		_ = upConn.Close()
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(clientConn, upConn)
		_ = clientConn.Close()
		done <- struct{}{}
	}()
	<-done
}
