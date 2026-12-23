package oauth

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"
)

// The authorize page: plain, self-contained (no external resources), strict CSP. Text from
// the client (its name) is escaped by html/template.

type pageData struct {
	Lang      string
	State     string // pending | error | info
	Client    string
	Code      string
	RequestID string
	Message   string
	Nonce     string
	T         map[string]string
}

var pageStrings = map[string]map[string]string{
	"en": {
		"title":      "Connect to Pigeonhole",
		"approveIn":  "Approve this connection in Pigeonhole (menu bar).",
		"codeLabel":  "Check that Pigeonhole shows the same code:",
		"clientNote": "Client (reported by the client):",
		"waiting":    "Waiting for approval…",
		"approved":   "Approved. Returning to the client…",
		"denied":     "Denied. You can close this page.",
		"expired":    "Expired. Start again from the client.",
		"badClient":  "Unknown client. Start again from the client.",
		"badRedirect": "The redirect address is not registered for this client. " +
			"Start again from the client.",
		"tooMany":    "Too many connection requests are waiting. Answer them in Pigeonhole, then try again.",
		"internal":   "Something went wrong. Try again.",
		"deviceInfo": "Approve the connection in Pigeonhole (menu bar). The code is shown in the client.",
	},
	"tr": {
		"title":       "Pigeonhole'a bağlan",
		"approveIn":   "Bu bağlantıyı Pigeonhole'da (menü çubuğu) onaylayın.",
		"codeLabel":   "Pigeonhole'un aynı kodu gösterdiğini kontrol edin:",
		"clientNote":  "İstemci (istemcinin bildirdiği):",
		"waiting":     "Onay bekleniyor…",
		"approved":    "Onaylandı. İstemciye dönülüyor…",
		"denied":      "Reddedildi. Bu sayfayı kapatabilirsiniz.",
		"expired":     "Süresi doldu. İstemciden yeniden başlatın.",
		"badClient":   "Bilinmeyen istemci. İstemciden yeniden başlatın.",
		"badRedirect": "Yönlendirme adresi bu istemci için kayıtlı değil. İstemciden yeniden başlatın.",
		"tooMany":     "Bekleyen çok fazla bağlantı isteği var. Önce Pigeonhole'da yanıtlayın, sonra yeniden deneyin.",
		"internal":    "Bir şeyler ters gitti. Yeniden deneyin.",
		"deviceInfo":  "Bağlantıyı Pigeonhole'da (menü çubuğu) onaylayın. Kod istemcide gösterilir.",
	},
}

func pageLang(r *http.Request) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language"))), "tr") {
		return "tr"
	}
	return "en"
}

func msg(lang, key string) string { return pageStrings[lang][key] }

var pageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>{{.T.title}}</title>
<style nonce="{{.Nonce}}">
:root { color-scheme: light dark; font-family: -apple-system, system-ui, sans-serif; }
body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: Canvas; color: CanvasText; }
main { max-width: 26rem; padding: 2rem; text-align: center; }
h1 { font-size: 1.25rem; margin: 0 0 1rem; }
p { line-height: 1.5; margin: .5rem 0; }
.code { font: 600 2rem ui-monospace, Menlo, monospace; letter-spacing: .15em; margin: 1rem 0; }
.muted { opacity: .7; font-size: .9rem; }
.client { font-weight: 600; word-break: break-word; }
</style>
</head>
<body>
<main>
<h1>{{.T.title}}</h1>
<p>{{.Message}}</p>
{{if eq .State "pending"}}
<p class="muted">{{.T.clientNote}} <span class="client">{{.Client}}</span></p>
<p class="muted">{{.T.codeLabel}}</p>
<div class="code">{{.Code}}</div>
<p id="status" role="status" aria-live="polite">{{.T.waiting}}</p>
<script nonce="{{.Nonce}}">
(function () {
  var id = {{.RequestID}};
  var text = { approved: {{.T.approved}}, denied: {{.T.denied}}, expired: {{.T.expired}} };
  var el = document.getElementById("status");
  function poll() {
    fetch("/oauth/authorize/status?request=" + encodeURIComponent(id), { cache: "no-store" })
      .then(function (r) { return r.json(); })
      .then(function (s) {
        if (s.status === "pending") { setTimeout(poll, 1500); return; }
        el.textContent = text[s.status] || text.expired;
        if (s.redirect) setTimeout(function () { location.replace(s.redirect); }, s.status === "approved" ? 300 : 1500);
      })
      .catch(function () { setTimeout(poll, 3000); });
  }
  poll();
})();
</script>
{{end}}
</main>
</body>
</html>
`))

func renderPage(w http.ResponseWriter, code int, d pageData) {
	nonce, err := randToken()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	d.Nonce = nonce
	d.T = pageStrings[d.Lang]
	var buf bytes.Buffer
	if err := pageTmpl.Execute(&buf, d); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'nonce-"+nonce+"'; connect-src 'self'; img-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(buf.Bytes())
}
