package main

import "net/http"

// aktifProje, giriş yapan müşterinin Keystone proje adını verir.
//
// Giriş sistemi gelene kadar DevStack'in hazır "demo" projesi kullanılır.
// 1. kişi burayı, oturumdaki müşterinin projesini döndürecek şekilde değiştirecek.
func aktifProje(r *http.Request) string {
	return "demo"
}
