package hash

import "net/http"

func Error(key string) func(http.ResponseWriter, string, int) {
	if key == "" {
		return http.Error
	}

	return func(res http.ResponseWriter, msg string, code int) {
		res.Header().Set(Header, Sum(key, []byte(msg+"\n")))
		http.Error(res, msg, code)
	}
}
