// CENG 459 dönem projesi: OpenStack üzerinde küçük bir bulut sağlayıcısı.
// Çalıştırmak için: go run .
package main

import (
	"embed"
	"html/template"
	"log"
	"net/http"
	"os"
)

// Ekranlar programın içine gömülür, ayrıca dosya taşımak gerekmez.
//
//go:embed templates static
var dosyalar embed.FS

// Site, bütün sayfaların ortak kullandığı şeyleri tutar.
type Site struct {
	bulut Bulut
}

// Yollar sitenin adreslerini kurar. Herkes kendi sayfalarını buraya ekler.
func (s *Site) Yollar() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.FileServerFS(dosyalar))
	mux.Handle("GET /{$}", http.RedirectHandler("/sunucu/olustur", http.StatusFound))

	// 2. kişi: sunucu oluşturma
	mux.HandleFunc("GET /sunucu/olustur", s.olusturFormu)
	mux.HandleFunc("POST /sunucu/olustur", s.olustur)
	mux.HandleFunc("GET /sunucu/{id}/kurulum", s.kurulum)
	mux.HandleFunc("GET /sunucu/{id}/durum", s.durum)

	// 1. kişi: kayıt ve giriş sayfaları

	// 3. kişi: "Sunucularım" sayfası, başlatma, durdurma, silme

	// Başka sitelerin kullanıcı adına form göndermesini engeller (CSRF).
	return http.NewCrossOriginProtection().Handler(mux)
}

// sayfa, templates/taban.html içine verilen sayfayı yerleştirip gönderir.
func (s *Site) sayfa(w http.ResponseWriter, kod int, ad string, veri any) {
	t, err := template.ParseFS(dosyalar, "templates/taban.html", "templates/"+ad)
	if err != nil {
		log.Printf("sayfa okunamadı: %v", err)
		http.Error(w, "Sayfa gösterilemedi.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(kod)
	_, sahte := s.bulut.(*SahteBulut)
	err = t.Execute(w, map[string]any{"DenemeModu": sahte, "Veri": veri})
	if err != nil {
		log.Printf("sayfa gönderilemedi: %v", err)
	}
}

// ayar, ortam değişkenini okur, yoksa varsayılanı verir.
func ayar(ad, varsayilan string) string {
	if deger := os.Getenv(ad); deger != "" {
		return deger
	}
	return varsayilan
}

func main() {
	bulut, err := BulutSec(ayar("BULUT", "sahte"))
	if err != nil {
		log.Fatal(err)
	}
	site := &Site{bulut: bulut}
	log.Println("Site açık: http://localhost:8080")
	log.Fatal(http.ListenAndServe("localhost:8080", site.Yollar()))
}
