export default {
  lang: "tr",
  og: "tr_TR",
  self: "Türkçe",
  ids: { audiences: "kimler-icin", approval: "onay", rules: "kurallar", safety: "guvenlik", install: "kurulum" },
  nav: {
    label: "Ana menü",
    home: "Pigeonhole ana sayfa",
    audiences: "Kimler için",
    safety: "Güvenlik",
    install: "Kurulum",
    skip: "İçeriğe geç",
    theme: "Koyu tema",
  },

  home: {
    title: "Pigeonhole: agent’ınız yalnızca açtığınız WhatsApp sohbetlerini görsün",
    description:
      "Claude Code, Codex, Cursor, OpenCode ve Claude Desktop yalnızca seçtiğiniz WhatsApp sohbetlerini okusun ve yanıtlasın. Mac’inizde çalışan, açık kaynaklı bir uygulama.",
    h1: ["Müşteri WhatsApp’a yazsın,", "agent’ınız halletsin."],
    lead: "Agent yalnızca sizin açtığınız sohbetleri görür, gerisi kapalı kalır.",
    watch: "Akışı izleyin",
  },

  rack: {
    label: "WhatsApp sohbetleriniz",
    hint: "Bir gözü açın, agent yalnızca onu görsün.",
    seen: "Agent’ın aldığı yanıt",
    open: ["bugs"],
    chats: [
      { id: "bugs", name: "Hata bildirimi", text: "Devam butonu çalışmıyor, Android 14." },
      { id: "family", name: "Aile", text: "Akşam yemeğe geliyor musunuz?" },
      { id: "dealers", name: "Bayi siparişleri", text: "40 koli A4 için fiyat alabilir miyim?" },
      { id: "bank", name: "Banka", text: "Onay kodunuz 000000. Paylaşmayın." },
      { id: "support", name: "Destek hattı", text: "Kargom kırık geldi, iade istiyorum." },
      { id: "football", name: "Halı saha", text: "Salı 21.00, bir kişi eksiğiz." },
      { id: "bakery", name: "Fırın siparişleri", text: "Yarın ona iki tepsi su böreği." },
      { id: "school", name: "3-B velileri", text: "Cuma kermesine kek getiren var mı?" },
    ],
    status: {
      some: "{open} sohbet açık, {shut} sohbet kapalı.",
      none: "Açık göz yok. Agent hiçbir şey görmez.",
      all: "Hepsini açtınız. Agent artık banka kodunuzu da okuyor.",
    },
  },

  requests: {
    h2: "Size gelen mesaj hangisine benziyor?",
    note: "Videolar 44 saniye, sessiz de anlaşılır. Kişiler, numaralar ve mesajlar uydurmadır.",
    tabs: "Mesaj örnekleri",
    play: "Videoyu oynat",
    chapters: "Videodaki adımlar",
    download: "Videoyu indirin",
    video: "{more}: tanıtım videosu",
    voice: "Sesli mesaj, {length}",
  },

  steps: ["Proje kurun", "Sohbetleri seçin", "Agent’ı bağlayın", "Siz onaylayın", "Agent çalışsın"],

  approval: {
    h2: "Her agent önce sizden izin ister",
    lead: "Onay kartı Mac’inizde açılır. Siz Onayla’ya basana kadar agent tek mesaj göremez.",
    alt: "Onay penceresi: isteyen program ve imzası, eşleşme kodu, seçilen proje, gönderme izni ve erişim süresi",
    notes: [
      ["İsteyen kim?", "Programın yolu ve imzası yazar. Kod, agent’ın gösterdiğiyle aynı olmalı."],
      ["Neyi görecek?", "Yalnızca seçtiğiniz projelerin sohbetlerini."],
      ["Yazabilecek mi?", "Siz açmadıkça yalnızca okur."],
      ["Ne zamana kadar?", "Bir saatten bir yıla, ya da süresiz."],
    ],
  },

  rules: {
    h2: "Bir ayarı çevirin, agent’ın aldığı yanıt değişsin",
    label: "Pigeonhole ayarları",
    switches: [
      { id: "mask", on: true, name: "Hassas verileri maskele", hint: "IBAN, TCKN ve kart numarası. Kapalı gelir, siz açarsınız." },
      { id: "write", on: true, name: "Göndermeye izin ver", hint: "Kapalıyken agent yalnızca okur." },
      { id: "quiet", on: false, name: "Sessiz saatler", hint: "Gönderim yalnızca seçtiğiniz saatlerde açılır." },
      { id: "stop", on: false, name: "Tüm gönderimi durdur", hint: "Menü çubuğundan tek tıkla, bütün agent’lar için." },
    ],
    customer: "Müşterinin yazdığı",
    reads: "Agent’ın okuduğu",
    replies: "Agent’ın yanıtı",
    message: "Kargom kırık geldi, iade istiyorum. IBAN:",
    iban: "TR47 0000 0000 0000 0000 0000 00",
    answer: "Geçmiş olsun, iade kaydınız açıldı: D-1042.",
    results: {
      sent: { code: "", text: "Gönderildi. Müşteri yanıtı WhatsApp’ta gördü." },
      write: { code: "read-only agent", text: "Gitmedi. Bu agent yalnızca okuyabilir." },
      quiet: { code: "Sending is paused by quiet hours until 09:00 …", text: "Gitmedi. Gönderim 09.00’da açılır." },
      stop: { code: "Sending is paused by the owner (kill switch) …", text: "Gitmedi. Siz sürdürene kadar hiçbir agent gönderemez." },
    },
    facts: [
      ["Hız sınırı kapatılamaz", "Agent başına dakikada 6, sohbet başına saatte 20, hesapta günde 200 gönderim."],
      ["Her istek kayda girer", "Okuma, gönderme, ret: hepsi Etkinlik sayfasında. Kayıt arayüzden silinemez."],
      ["Erişim süreli olabilir", "Süre dolunca agent’ın erişimi kaldırılır."],
      ["Kelime uyarısı kurulabilir", "Açarsanız “acil” geçen sohbetin adı size bildirim olarak gelir."],
    ],
  },

  data: {
    h2: "Ne Mac’inizde kalır, ne dışarı çıkar",
    stays: {
      h3: "Mac’inizde kalır",
      rows: [
        ["Projedeki sohbetler", "30 gün durur, süreyi siz değiştirirsiniz."],
        ["Etkinlik kaydı", "90 gün durur."],
        ["Sesli mesajın yazısı", "Mac’inizde çıkarılır, dosya yüklenmez."],
        ["Uygulamanın kendisi", "Sunucusu yoktur, yalnızca `127.0.0.1` adresini dinler."],
      ],
    },
    leaves: {
      h3: "Dışarı çıkar",
      body: "Agent’ın okuduğu mesajlar yapay zekâ sağlayıcınıza gider, orada onun koşulları geçerlidir. Uygulama yeni sürüm için 6 saatte bir GitHub’a bakar, sohbetlerinizden bir şey göndermez.",
    },
    dropped: {
      h3: "Hiç saklanmaz",
      body: "Projeye eklemediğiniz sohbetler kaydedilmeden atılır.",
    },
  },

  others: {
    h2: "Aynı kapı bu işlere de açılır",
    rows: [
      ["Site yöneticileri", "B blok asansörü yine durdu.", "Arızayı listeye işler, servis grubuna yazar."],
      ["Teknik servisler", "Kombi E04 veriyor, adres aynı.", "Arıza kodunu kılavuzda bulur, randevu önerir."],
      ["Kurslar ve öğretmenler", "Perşembe dersini kaydırabilir miyiz?", "Takvime bakar, boş saatleri yazar."],
      ["Etkinlik düzenleyenler", "Masamız kaç kişilik olacak?", "Davetli listesine bakıp yanıtlar."],
      ["Dernekler ve gönüllüler", "Cumartesi ben de gelebilirim.", "Adını listeye ekler, buluşma saatini yazar."],
    ],
    note: "Pigeonhole sohbeti açar. Takvime ve tabloya agent kendi araçlarıyla bakar.",
  },

  risk: {
    h2: "Bu, resmî bir WhatsApp istemcisi değil",
    body: [
      "WhatsApp otomatik ya da resmî olmayan istemcilere izin vermez. Numaranız kısıtlanabilir ya da yasaklanabilir.",
      "Kaybetmeyi göze alamayacağınız numarayı bağlamayın, toplu mesaj göndermeyin. Sohbetini açtığınız kişilere bunu söyleyin.",
    ],
  },

  install: {
    released: { h2: "Pigeonhole’u indirin", state: "Sürüm {version} yayında." },
    unreleased: {
      h2: "Pigeonhole’u kurun",
      state: "İlk sürüm henüz yayınlanmadı.",
      body: "Yayınlandığında indirme bağlantıları burada olacak. O güne kadar kaynaktan derleyebilirsiniz.",
      button: "GitHub Releases’i açın",
    },
    changes: "Bu sürümde neler var",
    files: { silicon: "macOS, Apple Silicon", intel: "macOS, Intel", windows: "Windows 10 ve 11" },
    hints: [
      ["Hangi Mac?", "Apple menüsünde Bu Mac Hakkında’yı açın. Çip yazıyorsa Apple Silicon, İşlemci yazıyorsa Intel."],
      ["Mac’e kurulum", "DMG’yi açın, Pigeonhole’u Applications klasörüne sürükleyin. macOS 13 ya da üstü gerekir."],
      ["Windows’a kurulum", "Dosyanın kod imzası yok, SmartScreen uyarabilir. Buradan indirdiyseniz Ek bilgi’ye, sonra Yine de çalıştır’a basın."],
    ],
    build: "Kaynaktan derleyin",
    needs: "Gerekenler: macOS 13 ya da üstü, Xcode Command Line Tools, Go 1.26, Rust, Node.js 22 ve pnpm.",
    copy: "Kopyala",
    copied: "Kopyalandı",
    clients: {
      caption: "Uygulamada Bağla’ya bastıktan sonra",
      rows: [
        ["Claude Code", "`/mcp` yazın, pigeonhole’u seçip Authenticate’e basın"],
        ["Codex", "`codex mcp login pigeonhole`"],
        ["OpenCode", "`opencode mcp auth pigeonhole`"],
        ["Cursor", "Cursor Settings içinde MCP’yi açıp giriş yapın"],
        ["Claude Desktop", "Tamamen kapatıp yeniden açın"],
      ],
      other: "Başka bir MCP uygulaması için adres: `http://127.0.0.1:47821/mcp`",
    },
  },

  changelog: {
    slug: "yenilikler",
    name: "Yenilikler",
    title: "Pigeonhole yenilikleri: sürüm sürüm değişiklikler",
    description: "Pigeonhole’un her sürümünde ne eklendi, ne değişti, ne düzeltildi: öne çıkanlar ve eksiksiz değişiklik listesi.",
    lead: "Her sürümde ne eklendi, ne değişti, ne düzeltildi.",
    release: "GitHub’daki sürüm sayfası",
    untranslated: "Bu sürümün Türkçe notları henüz hazır değil, şimdilik İngilizcesi gösteriliyor.",
    none: "Henüz yayınlanmış bir sürüm yok. İlk sürümün notları burada olacak.",
  },

  footer: {
    tagline: "Birçok agent, tek korunan kapı.",
    pages: "Kimler için",
    project: "Proje",
    releases: "Sürümler",
    security: "Güvenlik açığı bildirin",
    license: "GPL-3.0 lisansı",
    legal:
      "Pigeonhole’un WhatsApp ya da Meta ile bağı yoktur. WhatsApp, Claude, Codex, Cursor ve OpenCode adları sahiplerine aittir.",
    privacy: "Bu site çerez kullanmaz, ziyaretçiyi izlemez.",
  },

  audience: {
    flow: "Kurulumdan ilk yanıta beş adım",
    setting: "Önerilen ayar",
    prompt: "Agent’a şunu yazın",
    copy: "İstemi kopyala",
    copied: "Kopyalandı",
    more: "Aynı kurulumla başka neler olur",
    limits: "Baştan bilin",
    next: "Diğer işler",
    alt: {
      project: "Yeni proje penceresi, proje adı yazılmış",
      chats: "Grup ekle penceresi: bir grup eklenmiş, diğer sohbetler kapalı",
      connect: "Agent bağla penceresi: {client} eklendi",
      approve: "Onay penceresi: proje seçilmiş, göndermeye izin verilmiş",
    },
    shots: {
      activity: "Etkinlik sayfası: agent’ın okuduğu, denediği ve gönderdiği her istek zamanıyla listelenir",
      quiet: "Sessiz saatler ayarı: hafta içi 09.00 ile 18.00 arası, sıraya alma açık",
      masking: "Gizlilik ayarı: IBAN, T.C. kimlik numarası ve kart numarası gizleniyor",
      transcribe: "Ses ve video yazıya dökme: whisper-cli, ffmpeg ve small modeli hazır",
      projects: "Projeler sayfası: üç müşteri için üç ayrı proje, birine cursor bağlı",
    },
    did: { read: "Mesajı okudu", sent: "Yanıtı gönderdi", tried: "Başka müşterinin sohbetini istedi" },
  },

  audiences: {
    developers: {
      slug: "yazilimcilar",
      name: "Yazılımcılar",
      more: "Yazılımcılar için adım adım",
      tab: "Devam butonu çalışmıyor.",
      title: "Yazılımcılar için Pigeonhole: hata grubunu agent’ınız takip etsin",
      description: "Claude Code, Codex, Cursor, OpenCode ya da Claude Desktop müşterinin WhatsApp grubundaki hatayı okusun, kodda düzeltsin, yanıtı gruba yazsın.",
      h1: "Müşterinin hata grubunu agent’ınız takip etsin.",
      lead: "Claude Code, Codex, Cursor, OpenCode ya da Claude Desktop hatayı gruptan okur, kodunuzda düzeltir, yanıtı aynı gruba yazar.",
      steps: [
        "Müşterinin ya da uygulamanın adını verin.",
        "Hata bildirimlerinin geldiği grubu ekleyin. Aile grubunuz listede durur ama kapalı kalır.",
        "Claude Code satırında Bağla’ya basın, sonra Claude Code’da `/mcp` yazıp giriş yapın.",
        "Kod terminaldekiyle aynıysa projeyi seçin, göndermeye izin verin, onaylayın.",
        "Hatayı okur, düzeltir, testleri çalıştırır, sonucu gruba yazar.",
      ],
      setting: {
        title: "Ne yaptığını kayıttan okuyun",
        body: "Okuduğu, gönderdiği ve reddedilen her istek Etkinlik sayfasına düşer. Kayıt arayüzden silinemez.",
        shot: "activity",
        tips: ["İlk gün göndermeyi kapalı bırakın, yalnızca okusun.", "“acil” ve “çöktü” için kelime uyarısı açın."],
      },
      prompt:
        "Hata grubunu dinle. Yeni hata gelirse depoda yeniden üret, düzelt ve testleri çalıştır. Gruba yazmadan önce yanıtı bana göster.",
      uses: [
        ["Staging yine açılmıyor.", "Logları okur, nedeni ekip grubuna yazar."],
        ["Ekran görüntüsünü attım, bak.", "Görseli açar, hatalı ekranı kodda bulur."],
        ["2.5 ne zaman çıkıyor?", "Sürüm notlarına bakıp yanıtlar."],
      ],
      limits: [
        "Pigeonhole kodunuza dokunmaz. Depoya erişim, agent’ın kendi uygulamasından gelir.",
        "Grupta yazan herkesin mesajı agent’a gider. Gruptakilere haber verin.",
        "Agent siz oturumu açık tuttukça dinler. Kapatınca durur.",
      ],
    },
    sales: {
      slug: "satis",
      name: "Satış ekipleri",
      more: "Satış ekipleri için adım adım",
      tab: "40 koli için fiyat alabilir miyim?",
      title: "Satış ekipleri için Pigeonhole: fiyat soran müşteri beklemesin",
      description: "WhatsApp’tan gelen fiyat ve sipariş mesajlarını agent’ınız kendi fiyat listenizle yanıtlasın, onaylanan siparişi tablonuza yazsın.",
      h1: "Fiyat soran müşteri toplantınızın bitmesini beklemesin.",
      lead: "Agent fiyat listenizden yanıt verir, onaylanan siparişi tablonuza yazar.",
      steps: [
        "Toptan, perakende ya da bölge başına bir proje açın.",
        "Müşterinin numarasını yazın ya da bayi grubunu listeden ekleyin.",
        "Claude Desktop satırında Bağla’ya basın, uygulamayı kapatıp yeniden açın.",
        "Projeyi seçin, göndermeye izin verin, onaylayın.",
        "Fiyatı listenizden bulur, teklifi yazar, onayı tabloya işler.",
      ],
      setting: {
        title: "Gece yarısı teklif gitmesin",
        body: "Sessiz saatler gönderimi haftalık plana bağlar. Sıraya alma açıksa gece yazılan yanıt sabah gider.",
        shot: "quiet",
        tips: ["Sırada bekleyen yanıtı gitmeden iptal edebilirsiniz.", "72 saatte gidemeyen yanıt geçersiz olur."],
      },
      prompt:
        "Bayi mesajlarını fiyat-listesi.xlsx dosyasına göre yanıtla. İndirim isteyen ya da listede olmayan ürünü soran olursa yanıtlama, bana sor. Onaylanan siparişi siparisler.xlsx dosyasına ekle.",
      uses: [
        ["Geçen haftaki teklif hâlâ geçerli mi?", "Eski mesajı bulur, tarihe bakıp yanıtlar."],
        ["Siparişim yola çıktı mı?", "Kargo listenize bakar, takip numarasını yazar."],
        ["Katalog var mı?", "PDF’yi sohbete gönderir."],
      ],
      limits: [
        "Toplu mesaj aracı değildir. Bütün hesap için varsayılan sınır günde 200 gönderimdir.",
        "Agent yanlış fiyat yazabilir. İlk günlerde göndermeyi kapalı tutun, taslağı siz gönderin.",
        "Agent siz oturumu açık tuttukça yanıtlar. Kapatınca durur.",
      ],
    },
    support: {
      slug: "destek",
      name: "Destek ekipleri",
      more: "Destek ekipleri için adım adım",
      tab: "Kargom kırık geldi, iade istiyorum.",
      title: "Destek ekipleri için Pigeonhole: talebi okusun, IBAN’ı okumasın",
      description: "Destek agent’ınız WhatsApp’tan gelen talebi okuyup yanıtlasın. Maskeleme açıkken mesajdaki IBAN, TCKN ve kart numarası gizlenir.",
      h1: "Agent talebi okusun, IBAN’ı okumasın.",
      lead: "Maskeleme açıkken agent IBAN yerine [IBAN] görür. Müşterinin yazdığı asıl mesaj WhatsApp’ınızda durur.",
      steps: [
        "Destek hattınız için bir proje açın.",
        "Destek grubunu ekleyin. Müşteriler tek tek yazıyorsa numaralarını ekleyin.",
        "Codex satırında Bağla’ya basın, terminalde `codex mcp login pigeonhole` çalıştırın.",
        "Kod aynıysa projeyi seçin, göndermeye izin verin, onaylayın.",
        "Talebi okur, kaydı açar, numarasını müşteriye yazar.",
      ],
      setting: {
        title: "Önce maskelemeyi açın",
        body: "Kapalı gelir. Ayarlar’daki Gizlilik bölümünden açılır, telefon ve e-postayı da ekleyebilirsiniz.",
        shot: "masking",
        tips: ["Ayar okunamazsa Pigeonhole her şeyi maskeler.", "Kayda gizlenen değer değil, yalnızca sayısı yazılır."],
      },
      prompt:
        "Destek grubundaki yeni mesajları yanıtla. Her iade ve arıza için kayıt aç, numarasını müşteriye yaz. Hukuk ya da sağlık konusu gelirse yanıtlama, bana sor.",
      uses: [
        ["Şifremi unuttum, giremiyorum.", "Yardım sayfanızdaki adımları yazar."],
        ["D-1042 ne oldu?", "Kaydı bulur, son durumu yazar."],
        ["Üç gündür dönüş yok!", "Mesajı öne alır, sizi uyarır."],
      ],
      limits: [
        "Adlar ve sohbet kimlikleri maskelenmez. Kişi sohbetinin kimliğinde telefon numarası bulunur.",
        "Maskeleme yazıda çalışır, fotoğraftaki kart numarasını gizlemez.",
        "Çağrı merkezi yerine geçmez. Sohbet başına varsayılan sınır saatte 20 gönderimdir.",
      ],
    },
    shops: {
      slug: "kucuk-isletmeler",
      name: "Küçük işletmeler",
      more: "Küçük işletmeler için adım adım",
      tab: "Yarın ona iki tepsi su böreği.",
      title: "Küçük işletmeler için Pigeonhole: siparişler siz çalışırken yazılsın",
      description: "Fırın, butik ya da kuaför: WhatsApp’tan gelen siparişi agent’ınız okusun, müşteriye onay yazsın, yarının listesini hazırlasın. Sesli mesajlar Mac’inizde yazıya dökülür.",
      h1: "Siz tezgâhtayken sipariş defteri dolsun.",
      lead: "Sesli mesaj Mac’inizde yazıya dökülür. Agent siparişi onaylar, yarının listesini hazırlar.",
      steps: [
        "Dükkânınızın adını verin.",
        "Düzenli müşterilerinizin numaralarını ve sipariş grubunu ekleyin.",
        "Claude Desktop satırında Bağla’ya basın, uygulamayı kapatıp yeniden açın. Terminal gerekmez.",
        "Projeyi seçin, göndermeye izin verin, onaylayın.",
        "Siparişi okur, müşteriye onay yazar, listeye ekler.",
      ],
      setting: {
        title: "Sesli mesajları yazıya dökün",
        body: "Eklentiler sayfasından açılır. Homebrew ile whisper-cpp ve ffmpeg, bir de konuşma modeli ister.",
        shot: "transcribe",
        tips: ["small modeli 488 MB yer kaplar.", "Bunu bir kez kurmak için tanıdığınız bir yazılımcıdan yardım isteyin."],
      },
      prompt:
        "Sipariş mesajlarını oku. Ürün, adet ve saat belliyse onay yaz, eksikse sor. Akşam yedide yarının listesini hazırla.",
      uses: [
        ["Mavi elbisenin 38’i var mı?", "Butik: stok listesine bakar, ayırdığını yazar."],
        ["Cumartesi ikide boş musunuz?", "Kuaför: takvime bakar, uygun saati önerir."],
        ["Pazar açık mısınız?", "Çalışma saatlerinizi yazar."],
      ],
      limits: [
        "Mac’iniz uyursa Pigeonhole da uyur. Sipariş beklerken açık kalsın.",
        "Dükkânın tek numarasını bağlamadan önce riski okuyun: WhatsApp numarayı kısıtlayabilir.",
        "Agent siz oturumu açık tuttukça yanıtlar. Kapatınca durur.",
      ],
    },
    agencies: {
      slug: "ajanslar",
      name: "Ajanslar ve serbest çalışanlar",
      more: "Ajanslar için adım adım",
      tab: "Fotoğrafı kış sezonuna çevirelim mi?",
      title: "Ajanslar için Pigeonhole: her müşteri kendi projesinde kalsın",
      description: "Her müşteri için ayrı proje, ayrı agent ve süreli erişim. Agent yalnızca bağlandığı müşterinin WhatsApp sohbetlerini görsün.",
      h1: "Üç müşteriniz varsa üç ayrı göz açın.",
      lead: "Her müşterinin sohbeti kendi projesinde durur. Agent başka müşteriyi sorarsa not permitted yanıtını alır.",
      steps: [
        "Her müşteri için ayrı proje açın.",
        "O müşterinin grubunu ve yetkililerini ekleyin.",
        "Cursor satırında Bağla’ya basın, Cursor’ı yeniden yükleyip giriş yapın.",
        "Tek proje seçin, süreyi 7 gün yapın, onaylayın. Süre dolunca erişim biter.",
        "Kendi müşterisine çalışır, diğerlerini göremez.",
      ],
      setting: {
        title: "İş bitince erişim de bitsin",
        body: "Bir saatten bir yıla kadar süre verin. Süre dolunca Pigeonhole agent’ın bağlantısını keser.",
        shot: "projects",
        tips: ["Projeyi arşivlerseniz agent artık göremez.", "Bir agent’ın projelerini sonradan değiştirebilirsiniz."],
      },
      prompt:
        "Bu müşterinin isteklerini sırayla yap. Her iş bitince grupta kısaca haber ver. Fiyat ya da teslim tarihi sorulursa yanıtlama, bana sor.",
      uses: [
        ["Logoyu biraz büyütür müsünüz?", "Dosyada değiştirir, önizlemeyi yazar."],
        ["Bu ay ne yaptınız?", "Gruptaki işleri toplar, özet çıkarır."],
        ["Faturayı tekrar atar mısınız?", "Dosyayı bulur, sohbete gönderir."],
      ],
      limits: [
        "Aynı kişiyi iki projeye eklerseniz iki agent da onun sohbetini görür.",
        "Bir agent’a iki proje verirseniz ikisini de okur.",
        "Müşterinizle gizlilik sözleşmeniz varsa agent’ın yapay zekâ sağlayıcısını da kapsamalı.",
      ],
    },
  },

  missing: { title: "Bu göz boş", body: "Aradığınız sayfa yok ya da taşındı.", home: "Ana sayfaya dönün" },
};
