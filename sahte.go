package main

import (
	"context"
	"crypto/rand"
	"strings"
	"sync"
	"time"
)

// SahteBulut sunucuları bellekte tutar. Sunucu birkaç saniye BUILD durumunda
// kalır, sonra ACTIVE olur.
//
// Hata ekranlarını denemek için: adı "kota" ile başlayan sunucu kota hatası,
// "hata" ile başlayan sunucu kurulum hatası verir.
type SahteBulut struct {
	KurulumSuresi time.Duration

	kilit     sync.Mutex // aynı anda gelen istekler haritayı bozmasın
	sunucular map[string]sahteSunucu
}

type sahteSunucu struct {
	proje, ad string
	baslangic time.Time
}

func YeniSahteBulut() *SahteBulut {
	return &SahteBulut{KurulumSuresi: 6 * time.Second, sunucular: map[string]sahteSunucu{}}
}

func (b *SahteBulut) SunucuOlustur(_ context.Context, proje string, istek SunucuIstegi) (string, error) {
	if strings.HasPrefix(istek.Ad, "kota") {
		return "", errKota
	}
	b.kilit.Lock()
	defer b.kilit.Unlock()
	id := rand.Text()
	b.sunucular[id] = sahteSunucu{proje: proje, ad: istek.Ad, baslangic: time.Now()}
	return id, nil
}

func (b *SahteBulut) SunucuGetir(_ context.Context, proje, id string) (Sunucu, error) {
	b.kilit.Lock()
	defer b.kilit.Unlock()
	s, bulundu := b.sunucular[id]
	if !bulundu || s.proje != proje {
		return Sunucu{}, ErrBulunamadi
	}

	sonuc := Sunucu{ID: id, Ad: s.ad, Durum: "BUILD"}
	if time.Since(s.baslangic) < b.KurulumSuresi {
		return sonuc, nil
	}
	if strings.HasPrefix(s.ad, "hata") {
		sonuc.Durum = "ERROR"
		sonuc.Hata = kurulumHatasi("No valid host was found")
	} else {
		sonuc.Durum = "ACTIVE"
		sonuc.IP = "192.168.233.10"
	}
	return sonuc, nil
}
