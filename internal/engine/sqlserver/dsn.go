package sqlserver

import (
	"net/url"
	"strings"
)

// ConnectionString builds a connection string from a login's parts. server is host,
// host:port, host,port or host\instance. encrypt is "true", "false" or "strict"; empty means
// "true".
func ConnectionString(server, user, password, encrypt string, trustServerCertificate bool) string {
	host, instance, _ := strings.Cut(server, `\`)
	host = strings.Replace(host, ",", ":", 1)
	if encrypt == "" {
		encrypt = "true"
	}
	q := url.Values{}
	q.Set("encrypt", encrypt)
	if trustServerCertificate {
		q.Set("trustservercertificate", "true")
	}
	u := url.URL{Scheme: "sqlserver", Host: host, Path: instance, RawQuery: q.Encode()}
	if user != "" {
		u.User = url.UserPassword(user, password)
	}
	return u.String()
}
