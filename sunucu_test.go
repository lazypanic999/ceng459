package main

// Çalıştırmak için: go test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func yeniSite(kurulumSuresi time.Duration) (http.Handler, *SahteBulut) {
	bulut := YeniSahteBulut()
	bulut.KurulumSuresi = kurulumSuresi
	return (&Site{bulut: bulut}).Yollar(), bulut
}

func formGonder(site http.Handler, ad, paket, sistem string) *httptest.ResponseRecorder {
	form := url.Values{"ad": {ad}, "paket": {paket}, "isletim_sistemi": {sistem}}
	r := httptest.NewRequest("POST", "/sunucu/olustur", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	site.ServeHTTP(w, r)
	return w
}

// durumSor, formun yönlendirdiği sunucunun durumunu okur.
func durumSor(t *testing.T, site http.Handler, cevap *httptest.ResponseRecorder) Sunucu {
	t.Helper()
	if cevap.Code != http.StatusSeeOther {
		t.Fatalf("form kabul edilmedi: %d", cevap.Code)
	}
	adres := strings.Replace(cevap.Header().Get("Location"), "/kurulum", "/durum", 1)
	w := httptest.NewRecorder()
	site.ServeHTTP(w, httptest.NewRequest("GET", adres, nil))
	var s Sunucu
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatalf("durum okunamadı (%d): %v", w.Code, err)
	}
	return s
}

func TestFormGonderilinceSunucuKurulur(t *testing.T) {
	site, _ := yeniSite(0)
	s := durumSor(t, site, formGonder(site, "web-1", "small", "cirros"))
	if s.Ad != "web-1" || s.Durum != "ACTIVE" || s.IP == "" {
		t.Errorf("beklenmeyen sunucu: %+v", s)
	}
}

func TestKurulumBiteneKadarBuildGorunur(t *testing.T) {
	site, _ := yeniSite(time.Hour)
	s := durumSor(t, site, formGonder(site, "web-1", "medium", "ubuntu"))
	if s.Durum != "BUILD" {
		t.Errorf("durum %q, BUILD olmalıydı", s.Durum)
	}
}

func TestHataliFormSunucuAcmaz(t *testing.T) {
	site, bulut := yeniSite(0)
	for _, f := range [][3]string{
		{"", "small", "cirros"},
		{"1web", "small", "cirros"},
		{"çok güzel", "small", "cirros"},
		{strings.Repeat("a", 31), "small", "cirros"},
		{"web-1", "dev", "cirros"},
		{"web-1", "small", "windows"},
	} {
		if w := formGonder(site, f[0], f[1], f[2]); w.Code != http.StatusBadRequest {
			t.Errorf("%q kabul edildi: %d", f, w.Code)
		}
	}
	if len(bulut.sunucular) != 0 {
		t.Errorf("%d sunucu açılmış", len(bulut.sunucular))
	}
}

func TestKotaHatasiFormdaGorunur(t *testing.T) {
	site, _ := yeniSite(0)
	sayfa := formGonder(site, "kota-1", "small", "cirros").Body.String()
	if !strings.Contains(sayfa, "kotanız doldu") || !strings.Contains(sayfa, `value="kota-1"`) {
		t.Error("kota mesajı ya da yazılan ad sayfada yok")
	}
}

func TestKurulumHatasiBildirilir(t *testing.T) {
	site, _ := yeniSite(0)
	s := durumSor(t, site, formGonder(site, "hata-1", "small", "cirros"))
	if s.Durum != "ERROR" || !strings.Contains(s.Hata, "yeterli yer yok") {
		t.Errorf("beklenmeyen sunucu: %+v", s)
	}
}

func TestBaskaProjeninSunucusuGorunmez(t *testing.T) {
	bulut := YeniSahteBulut()
	id, _ := bulut.SunucuOlustur(t.Context(), "ali", SunucuIstegi{Ad: "web-1"})
	if _, err := bulut.SunucuGetir(t.Context(), "veli", id); !errors.Is(err, ErrBulunamadi) {
		t.Errorf("başka projenin sunucusu görünüyor: %v", err)
	}
}
