package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/config"
	"github.com/gophercloud/gophercloud/v2/openstack/config/clouds"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
)

// OpenStackBulut, clouds.yaml'daki yönetici hesabıyla bağlanır ve işi
// müşterinin projesinde yapar.
type OpenStackBulut struct {
	cloud string // clouds.yaml içindeki ad
	ag    string // sunucuların bağlanacağı ağ

	kilit       sync.Mutex
	baglantilar map[string]*baglanti // proje adı -> bağlantı
}

// baglanti, bir projeye açılmış OpenStack oturumudur.
type baglanti struct {
	projeID string
	nova    *gophercloud.ServiceClient // sunucular
	glance  *gophercloud.ServiceClient // imajlar
	neutron *gophercloud.ServiceClient // ağlar
}

func YeniOpenStackBulut(cloud, ag string) *OpenStackBulut {
	return &OpenStackBulut{cloud: cloud, ag: ag, baglantilar: map[string]*baglanti{}}
}

// baglan, projeye bağlanır. Aynı proje için açılan bağlantı tekrar kullanılır.
func (b *OpenStackBulut) baglan(ctx context.Context, proje string) (*baglanti, error) {
	b.kilit.Lock()
	defer b.kilit.Unlock()
	if bag, bulundu := b.baglantilar[proje]; bulundu {
		return bag, nil
	}

	giris, bolge, tls, err := clouds.Parse(clouds.WithCloudName(b.cloud), clouds.WithProjectName(proje))
	if err != nil {
		return nil, err
	}
	giris.AllowReauth = true // oturum süresi dolunca kendisi yeniden girsin
	istemci, err := config.NewProviderClient(ctx, giris, config.WithTLSConfig(tls))
	if err != nil {
		return nil, err
	}

	token, tamam := istemci.GetAuthResult().(tokens.CreateResult)
	if !tamam {
		return nil, errors.New("Keystone v3 yanıtı bekleniyordu")
	}
	p, err := token.ExtractProject()
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("oturum bir projeye bağlı değil")
	}

	bag := &baglanti{projeID: p.ID}
	if bag.nova, err = openstack.NewComputeV2(istemci, bolge); err != nil {
		return nil, err
	}
	if bag.glance, err = openstack.NewImageV2(istemci, bolge); err != nil {
		return nil, err
	}
	if bag.neutron, err = openstack.NewNetworkV2(istemci, bolge); err != nil {
		return nil, err
	}
	b.baglantilar[proje] = bag
	return bag, nil
}

func (b *OpenStackBulut) SunucuOlustur(ctx context.Context, proje string, istek SunucuIstegi) (string, error) {
	id, err := b.sunucuOlustur(ctx, proje, istek)
	if err != nil {
		log.Printf("sunucu açılamadı: %v", err)
		return "", kullaniciyaCevir(err)
	}
	return id, nil
}

func (b *OpenStackBulut) sunucuOlustur(ctx context.Context, proje string, istek SunucuIstegi) (string, error) {
	paket, _ := secenekBul(Paketler, istek.Paket)
	sistem, _ := secenekBul(IsletimSistemleri, istek.IsletimSistemi)

	bag, err := b.baglan(ctx, proje)
	if err != nil {
		return "", err
	}
	flavorID, err := flavorBul(ctx, bag.nova, paket)
	if err != nil {
		return "", err
	}
	imajID, err := imajBul(ctx, bag.glance, sistem)
	if err != nil {
		return "", err
	}
	agID, err := agBul(ctx, bag.neutron, b.ag)
	if err != nil {
		return "", err
	}

	sunucu, err := servers.Create(ctx, bag.nova, servers.CreateOpts{
		Name:      istek.Ad,
		FlavorRef: flavorID,
		ImageRef:  imajID,
		Networks:  []servers.Network{{UUID: agID}},
	}, nil).Extract()
	if err != nil {
		return "", err
	}
	return sunucu.ID, nil
}

func (b *OpenStackBulut) SunucuGetir(ctx context.Context, proje, id string) (Sunucu, error) {
	bag, err := b.baglan(ctx, proje)
	if err != nil {
		log.Printf("OpenStack'e bağlanılamadı: %v", err)
		return Sunucu{}, kullaniciyaCevir(err)
	}
	s, err := servers.Get(ctx, bag.nova, id).Extract()
	if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
		return Sunucu{}, ErrBulunamadi
	}
	if err != nil {
		log.Printf("sunucu durumu okunamadı: %v", err)
		return Sunucu{}, kullaniciyaCevir(err)
	}
	// Yönetici hesabı herkesin sunucusunu görebilir, projeyi biz kontrol ediyoruz.
	if s.TenantID != bag.projeID {
		return Sunucu{}, ErrBulunamadi
	}

	sonuc := Sunucu{ID: s.ID, Ad: s.Name, Durum: s.Status, IP: ipv4Bul(s)}
	if s.Status == "ERROR" {
		log.Printf("sunucu %s kurulamadı: %s", s.ID, s.Fault.Message)
		sonuc.Hata = kurulumHatasi(s.Fault.Message)
	}
	return sonuc, nil
}

func flavorBul(ctx context.Context, nova *gophercloud.ServiceClient, paket Secenek) (string, error) {
	sayfalar, err := flavors.ListDetail(nova, nil).AllPages(ctx)
	if err != nil {
		return "", err
	}
	liste, err := flavors.ExtractFlavors(sayfalar)
	if err != nil {
		return "", err
	}
	for _, f := range liste {
		if f.Name == paket.OpenStack {
			return f.ID, nil
		}
	}
	return "", KullaniciHatasi(fmt.Sprintf("OpenStack'te '%s' paketi yok.", paket.OpenStack))
}

func imajBul(ctx context.Context, glance *gophercloud.ServiceClient, sistem Secenek) (string, error) {
	sayfalar, err := images.List(glance, images.ListOpts{Status: images.ImageStatusActive}).AllPages(ctx)
	if err != nil {
		return "", err
	}
	liste, err := images.ExtractImages(sayfalar)
	if err != nil {
		return "", err
	}
	for _, i := range liste {
		if strings.HasPrefix(i.Name, sistem.OpenStack) {
			return i.ID, nil
		}
	}
	return "", KullaniciHatasi(sistem.Ad + " imajı OpenStack'e yüklenmemiş.")
}

func agBul(ctx context.Context, neutron *gophercloud.ServiceClient, ad string) (string, error) {
	sayfalar, err := networks.List(neutron, networks.ListOpts{Name: ad}).AllPages(ctx)
	if err != nil {
		return "", err
	}
	liste, err := networks.ExtractNetworks(sayfalar)
	if err != nil {
		return "", err
	}
	if len(liste) == 0 {
		return "", KullaniciHatasi(fmt.Sprintf("OpenStack'te '%s' ağı bulunamadı.", ad))
	}
	return liste[0].ID, nil
}

// ipv4Bul, sunucunun ilk IPv4 adresini verir. Kurulum bitmeden boş olabilir.
func ipv4Bul(s *servers.Server) string {
	for _, ag := range s.Addresses {
		adresler, _ := ag.([]any)
		for _, a := range adresler {
			adres, _ := a.(map[string]any)
			if adres["version"] == float64(4) {
				ip, _ := adres["addr"].(string)
				return ip
			}
		}
	}
	return ""
}

// kullaniciyaCevir, teknik hatayı kullanıcıya gösterilecek mesaja çevirir.
func kullaniciyaCevir(err error) error {
	if k, tamam := errors.AsType[KullaniciHatasi](err); tamam {
		return k
	}
	if gophercloud.ResponseCodeIs(err, http.StatusForbidden) &&
		strings.Contains(strings.ToLower(err.Error()), "quota") {
		return errKota
	}
	return errGenel
}
