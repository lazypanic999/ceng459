package main

// 2. kişi: "Sunucu oluştur" formu ve kurulum bitene kadar bekleme ekranı.

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

// Sunucu adı makinenin hostname'i de olduğu için Türkçe harf ve boşluk olamaz.
var adKurali = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]{1,29}$`)

// Adresten gelen id OpenStack'e gönderiliyor, içinde "/" gibi karakterler olmasın.
var idKurali = regexp.MustCompile(`^[a-zA-Z0-9-]+$`)

// formVerisi, olustur.html sayfasının gösterdiği bilgilerdir.
type formVerisi struct {
	Paketler  []Secenek
	Sistemler []Secenek
	Istek     SunucuIstegi      // kullanıcının yazdıkları, hata olunca kaybolmasın
	Hatalar   map[string]string // alan adı -> hata
	GenelHata string
}

func (s *Site) formuGoster(w http.ResponseWriter, kod int, veri formVerisi) {
	veri.Paketler = Paketler
	veri.Sistemler = IsletimSistemleri
	s.sayfa(w, kod, "olustur.html", veri)
}

func (s *Site) olusturFormu(w http.ResponseWriter, r *http.Request) {
	s.formuGoster(w, http.StatusOK, formVerisi{
		Istek: SunucuIstegi{Paket: "small", IsletimSistemi: "cirros"},
	})
}

func (s *Site) olustur(w http.ResponseWriter, r *http.Request) {
	istek := SunucuIstegi{
		Ad:             strings.TrimSpace(r.PostFormValue("ad")),
		Paket:          r.PostFormValue("paket"),
		IsletimSistemi: r.PostFormValue("isletim_sistemi"),
	}
	if hatalar := formHatalari(istek); len(hatalar) > 0 {
		s.formuGoster(w, http.StatusBadRequest, formVerisi{Istek: istek, Hatalar: hatalar})
		return
	}

	id, err := s.bulut.SunucuOlustur(r.Context(), aktifProje(r), istek)
	if err != nil {
		s.formuGoster(w, http.StatusBadGateway, formVerisi{Istek: istek, GenelHata: err.Error()})
		return
	}
	http.Redirect(w, r, "/sunucu/"+id+"/kurulum", http.StatusSeeOther)
}

func formHatalari(istek SunucuIstegi) map[string]string {
	hatalar := map[string]string{}
	if !adKurali.MatchString(istek.Ad) {
		hatalar["ad"] = "2-30 karakter olsun, harfle başlasın. Yalnızca İngilizce harf, rakam ve tire kullanın."
	}
	if _, bulundu := secenekBul(Paketler, istek.Paket); !bulundu {
		hatalar["paket"] = "Bir paket seçin."
	}
	if _, bulundu := secenekBul(IsletimSistemleri, istek.IsletimSistemi); !bulundu {
		hatalar["isletim_sistemi"] = "Bir işletim sistemi seçin."
	}
	return hatalar
}

// kurulum bekleme ekranıdır. Sayfadaki JavaScript durumu aşağıdaki adresten sorar.
func (s *Site) kurulum(w http.ResponseWriter, r *http.Request) {
	s.sayfa(w, http.StatusOK, "kurulum.html", "/sunucu/"+r.PathValue("id")+"/durum")
}

func (s *Site) durum(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idKurali.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	sunucu, err := s.bulut.SunucuGetir(r.Context(), aktifProje(r), id)
	if errors.Is(err, ErrBulunamadi) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sunucu)
}
