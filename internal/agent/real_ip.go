package agent

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"

	"practice/internal/logger"

	"go.uber.org/zap"
)

const routeLookupTimeout = time.Second

func resolveRealIP(serverURL string) string {
	ip, routeErr := routeIP(serverURL)
	if routeErr == nil {
		return ip
	}

	ip, ifaceErr := interfaceIP()
	if ifaceErr == nil {
		return ip
	}

	logger.Log.Info("agent host ip not detected, X-Real-IP header is not sent",
		zap.String("server_url", serverURL),
		zap.Error(errors.Join(routeErr, ifaceErr)))
	return ""
}

func routeIP(serverURL string) (string, error) {
	u, err := url.Parse(serverURL)
	if err != nil {
		return "", err
	}

	port := u.Port()
	if port == "" {
		port = "80"
	}

	d := net.Dialer{Timeout: routeLookupTimeout}
	conn, err := d.Dial("udp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return "", err
	}
	defer conn.Close()

	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.IP == nil || addr.IP.IsUnspecified() {
		return "", fmt.Errorf("не удалось определить локальный адрес маршрута к %s", u.Host)
	}
	return addr.IP.String(), nil
}

func interfaceIP() (string, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "", err
	}

	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() {
			continue
		}
		if ip4 := ipNet.IP.To4(); ip4 != nil {
			return ip4.String(), nil
		}
	}
	return "", errors.New("нет IPv4-адреса сетевого интерфейса, кроме loopback")
}
