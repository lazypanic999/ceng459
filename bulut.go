package main

import (
	"context"
	"fmt"
	"strings"
)

// Bulut, sitenin OpenStack'ten istediği işlerdir. İki hali var:
//
//	SahteBulut      DevStack olmadan denemek için (sahte.go)
//	OpenStackBulut  gerçek OpenStack (openstack.go)
//
// Site hangisini kullandığını bilmez, BULUT ortam değişkeni seçer.
type Bulut interface {
	// SunucuOlustur kurulumu başlatır ve bitmesini beklemeden sunucunun id'sini verir.
	SunucuOlustur(ctx context.Context, proje string, istek SunucuIstegi) (string, error)
	// SunucuGetir sunucunun şu anki halini verir.
	// Sunucu yoksa ya da başka projeye aitse ErrBulunamadi döner.
	SunucuGetir(ctx context.Context, proje, id string) (Sunucu, error)
}

// SunucuIstegi formdan gelen bilgilerdir.
type SunucuIstegi struct {
	Ad             string
	Paket          string
	IsletimSistemi string
}

// Sunucu, ekranda gösterilen sunucu bilgisidir.
type Sunucu struct {
	ID    string `json:"id"`
	Ad    string `json:"ad"`
	Durum string `json:"durum"` // OpenStack durumu: BUILD, ACTIVE, ERROR...
	IP    string `json:"ip"`
	Hata  string `json:"hata"`
}

// Secenek, formdaki bir paket ya da işletim sistemidir.
type Secenek struct {
	Kod       string // formda gönderilen değer
	Ad        string // ekranda görünen ad
	Aciklama  string
	OpenStack string // OpenStack'teki flavor adı ya da imaj adının başlangıcı
}

// Paketler, DevStack'in hazır flavor'larına karşılık gelir.
var Paketler = []Secenek{
	{Kod: "small", Ad: "Small", Aciklama: "1 vCPU, 512 MB RAM, 5 GB disk", OpenStack: "ds512M"},
	{Kod: "medium", Ad: "Medium", Aciklama: "1 vCPU, 1 GB RAM, 10 GB disk", OpenStack: "ds1G"},
}

// IsletimSistemleri imaj adının başlangıcıyla aranır, sürüm numarası değişse de bulunur.
var IsletimSistemleri = []Secenek{
	{Kod: "cirros", Ad: "CirrOS (küçük test sistemi)", OpenStack: "cirros"},
	{Kod: "ubuntu", Ad: "Ubuntu 24.04", OpenStack: "noble-server-cloudimg"},
}

func secenekBul(liste []Secenek, kod string) (Secenek, bool) {
	for _, s := range liste {
		if s.Kod == kod {
			return s, true
		}
	}
	return Secenek{}, false
}

// KullaniciHatasi, mesajı doğrudan kullanıcıya gösterilebilen hatadır.
type KullaniciHatasi string

func (h KullaniciHatasi) Error() string { return string(h) }

const (
	ErrBulunamadi = KullaniciHatasi("Sunucu bulunamadı.")
	errGenel      = KullaniciHatasi("OpenStack'e ulaşılamadı ya da istek reddedildi. Biraz sonra tekrar deneyin.")
	errKota       = KullaniciHatasi("Sunucu kotanız doldu. Yeni sunucu açmak için önce birini silin.")
)

// kurulumHatasi, Nova'nın İngilizce hatasını kullanıcının anlayacağı hale getirir.
func kurulumHatasi(mesaj string) string {
	if strings.Contains(strings.ToLower(mesaj), "no valid host") {
		return "Bulutta bu paket için yeterli yer yok. Daha küçük bir paket deneyin."
	}
	return "Sunucu kurulamadı. Tekrar deneyin, sürerse yöneticiye haber verin."
}

// BulutSec, BULUT ayarına göre sahte ya da gerçek bağlantıyı verir.
func BulutSec(tur string) (Bulut, error) {
	switch tur {
	case "sahte":
		return YeniSahteBulut(), nil
	case "openstack":
		return YeniOpenStackBulut(ayar("OS_CLOUD", "devstack-admin"), ayar("AG", "shared")), nil
	}
	return nil, fmt.Errorf("BULUT 'sahte' ya da 'openstack' olmalı, %q değil", tur)
}
