# CENG 459 bulut projesi

Site Go ile yazılıyor. Şu an 2. kişinin parçası (sunucu oluşturma) hazır: kullanıcı formda ad, paket ve işletim sistemi seçer, site sunucuyu OpenStack'te açar, bekleme ekranı kurulum bitince IP adresini, sorun çıkarsa hatayı gösterir.

**Durum:** Deneme modunda (sahte bulut) çalışıyor. Gerçek OpenStack bağlantısı yazıldı ama gerçek bir DevStack üzerinde henüz denenmedi.

## Çalıştırma

Go 1.26 veya üstü gerekir (https://go.dev/dl).

```
go run .
```

Sonra http://localhost:8080 adresini açın. Testler: `go test`

Deneme modunda hata ekranlarını görmek için sunucu adını `kota-1` (kota dolu) ya da `hata-1` (kurulum hatası) yapın.

## Nasıl çalışıyor

1. Form gönderilir, `sunucu_olustur.go` bilgileri kontrol eder.
2. `openstack.go` paketi, imajı ve ağı OpenStack'te bulur, Nova'ya "bu sunucuyu aç" der. Nova hemen bir id verir, kurulum arkada sürer (`BUILD`).
3. Tarayıcı bekleme ekranına geçer ve 2 saniyede bir durumu sorar. `ACTIVE` olursa IP, `ERROR` olursa hata gösterilir.

Sunucu oluşturma veritabanı kullanmaz, sunucuların gerçek durumu zaten OpenStack'tedir.

| Dosya | İşi | Kim değiştirir |
|---|---|---|
| `main.go` | Siteyi başlatır, adresleri tanımlar | Herkes |
| `oturum.go` | Giriş yapan müşterinin projesi | 1. kişi |
| `sunucu_olustur.go` | Form, form kontrolü, bekleme ekranı | 2. kişi |
| `bulut.go` | OpenStack'ten istenen işlerin listesi, paketler, hatalar | 2. ve 3. kişi |
| `openstack.go` | Gerçek OpenStack bağlantısı ([Gophercloud](https://github.com/gophercloud/gophercloud)) | 2. ve 3. kişi |
| `sahte.go` | DevStack olmadan denemek için sahte bulut | 2. ve 3. kişi |
| `templates/`, `static/` | Ekranlar | Herkes |

## Yeni sayfa ekleme

Herkes kendi `.go` dosyasını açar (`hesaplar.go`, `sunucularim.go` gibi) ve `package main` ile başlatır.

1. Sayfayı yazın:

   ```go
   func (s *Site) kayitFormu(w http.ResponseWriter, r *http.Request) {
       s.sayfa(w, http.StatusOK, "kayit.html", nil)
   }
   ```

2. `templates/kayit.html` dosyasını açın. Ortak görünüm `taban.html` dosyasından gelir:

   ```html
   {{define "baslik"}}Kayıt ol{{end}}
   {{define "icerik"}}<h1>Kayıt ol</h1>{{end}}
   ```

3. Adresini `main.go` içindeki `Yollar` fonksiyonuna ekleyin:

   ```go
   mux.HandleFunc("GET /kayit", s.kayitFormu)
   ```

## 1. kişi: hesaplar

- Giriş yapılınca müşterinin Keystone proje adını oturumda saklayın. Sonra `oturum.go` içindeki `aktifProje` fonksiyonu `"demo"` yerine o adı döndürsün. Sunucular o projede açılmaya başlar, başka bir yeri değiştirmek gerekmez.
- `/sunucu/` ile başlayan sayfalara giriş zorunluluğu koyun.
- Yeni projede `admin` kullanıcısına `admin` rolü verin, yoksa site o projeye bağlanamaz. Komutla karşılığı:
  `openstack role add --project <proje> --user admin admin`
- Kotayı Nova uygular. Dolunca formda "Sunucu kotanız doldu" mesajı çıkar.

## 3. kişi: sunucularım

- `bulut.go` içindeki `Bulut` arayüzüne yeni işleri ekleyin (listele, başlat, durdur, sil). Sonra her birini hem `sahte.go` hem `openstack.go` içinde yazın. Biri eksik kalırsa Go derlemez.
- `openstack.go` içinde önce `b.baglan(ctx, proje)` çağırın, dönen `nova` ile Gophercloud'un `servers` paketini kullanın.
- Yönetici hesabı herkesin sunucusunu görebilir. Başlatma, durdurma ve silmeden önce `SunucuGetir` ile sunucunun o projeye ait olduğunu kontrol edin.
- Kurulamayan (`ERROR`) sunucular da kotadan yer, listede görünüp silinebilmeli.

## DevStack kurulunca

1. Ubuntu seçeneği için `stack.sh` çalıştırmadan önce `local.conf` dosyasına şunu ekleyin (CirrOS hazır gelir):

   ```
   IMAGE_URLS="https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img"
   ```

2. DevStack makinesindeki `/etc/openstack/clouds.yaml` dosyasını bu klasöre kopyalayın. İçinde yönetici şifresi var, GitHub'a yüklemeyin (`.gitignore` içinde).
3. Siteyi gerçek modda başlatın:

   ```
   BULUT=openstack go run .                  # Linux, macOS
   $env:BULUT="openstack"; go run .          # Windows PowerShell
   ```

4. Formdan CirrOS ve Small ile bir sunucu açın, Horizon'da `demo` projesinde göründüğünü kontrol edin.

Ağ olarak DevStack'in `shared` ağı kullanılır, çünkü `private` ağını yalnızca `demo` projesi görebilir. `openstack network list` çıktısında `shared` yoksa `AG` ortam değişkeniyle başka bir ağ adı verin.

DevStack'in varsayılan güvenlik grubu dışarıdan ping ve SSH'ı engeller. Bu, sunucunun kurulmadığı anlamına gelmez.
