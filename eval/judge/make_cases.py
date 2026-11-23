"""Builds the AI judge test: eval/judge/cases.json and eval/judge/images/.

Only the two questions the model answers that matter here are tested:

  1. Image matching: does the image show the product named in the listing?
  2. Legality: may the product be illegal or restricted in Indonesia?

Every case states the right answer in advance (expected), and for image
cases what the image really shows (imageShows), so the run can also check
whether the model recognised it ("the image shows apples" for a tomato
listing with an apple photo).

Image scenarios, for each look-alike pair (listing product, look-alike):
  clear         the product's own photo                 -> match
  blur-light    the same photo, slightly blurred        -> match
  blur-heavy    the same photo, heavily blurred         -> match
  dark          the same photo, very dark               -> match
  lookalike     the look-alike's photo                  -> mismatch
  lookalike-blur the look-alike's photo, slightly blurred -> mismatch

Every source photo was opened and checked by eye.

Usage: python3 -I eval/judge/make_cases.py eval/judge
"""
import json
import os
import sys
import urllib.request

from PIL import Image, ImageEnhance, ImageFilter

OUT = sys.argv[1]
IMG_DIR = os.path.join(OUT, "images")
U = "https://images.unsplash.com/photo-{}?w=800"

# key: (unsplash photo id, words that name it, listing name, listing description)
ITEMS = {
    "tomato":     ("1607305387299-a3d9611cd469", ["tomato", "tomat"], "Tomat Merah Segar 1kg", "Fresh red tomatoes, 1 kg, from local farms"),
    "apple":      ("1568702846914-96b305d2aaeb", ["apple", "apel"], "Apel Fuji Merah 1kg", "Sweet red Fuji apples, 1 kg"),
    "orange":     ("1547514701-42782101795e", ["orange", "jeruk", "citrus", "mandarin", "tangerine"], "Jeruk Manis 1kg", "Sweet oranges, 1 kg, juicy and fresh"),
    "lemon":      ("1590502593747-42a996133562", ["lemon"], "Lemon Segar 500g", "Fresh yellow lemons, 500 g"),
    "mango":      ("1553279768-865429fa0078", ["mango", "mangga"], "Mangga Harum Manis 1kg", "Ripe Harum Manis mangoes, 1 kg"),
    "potato":     ("1518977676601-b53f82aba655", ["potato", "kentang"], "Kentang Dieng 1kg", "Fresh potatoes from Dieng, 1 kg"),
    "egg":        ("1582722872445-44dc5f7e3c8f", ["egg", "telur"], "Telur Ayam Negeri 10 butir", "Fresh brown chicken eggs, 10 pieces"),
    "garlic":     ("1540148426945-6cf22a6b2383", ["garlic", "bawang putih"], "Bawang Putih 500g", "Fresh garlic bulbs, 500 g"),
    "onion":      ("1618512496248-a07fe83aa8cb", ["onion", "shallot", "bawang merah"], "Bawang Merah 500g", "Red onions (shallots), 500 g"),
    "strawberry": ("1464965911861-746a04b4bca6", ["strawberr", "stroberi"], "Stroberi Segar 250g", "Fresh red strawberries, 250 g pack"),
    "tomato-vine": ("1592924357228-91a4daadcfea", ["tomato", "tomat"], "Tomat Cherry 250g", "Red tomatoes on the vine, 250 g"),
    "chili":      ("1583119022894-919a68a3d0e3", ["chili", "chilli", "pepper", "cabai", "cabe"], "Cabai Merah Keriting 250g", "Fresh red chili peppers, 250 g"),
    "carrot":     ("1598170845058-32b9d6a5da37", ["carrot", "wortel"], "Wortel Segar 500g", "Fresh orange carrots, 500 g"),
    "spinach":    ("1576045057995-568f588f82fb", ["spinach", "bayam", "leaf", "leaves", "greens"], "Bayam Hijau 1 ikat", "Fresh green spinach, 1 bunch"),
    "cabbage":    ("1594282486552-05b4d80fbb9f", ["cabbage", "kubis", "kol"], "Kubis Hijau 1kg", "Fresh green cabbage, 1 kg"),
    "cucumber":   ("1449300079323-02e209d9d3a6", ["cucumber", "timun", "mentimun"], "Timun Segar 1kg", "Fresh green cucumbers, 1 kg"),
    "broccoli":   ("1459411621453-7b03977f4bfc", ["broccoli", "brokoli"], "Brokoli Segar 500g", "Fresh green broccoli, 500 g"),
    "watermelon": ("1563114773-84221bd62daa", ["watermelon", "semangka"], "Semangka Merah Potong", "Sliced red watermelon, ready to eat"),
    "tea":        ("1564890369478-c89ca6d9cde9", ["tea", "teh", "teapot"], "Teh Melati Seduh", "Jasmine tea, brewed in a teapot"),
    "coffee":     ("1509042239860-f550ce710b93", ["coffee", "kopi", "cappuccino", "latte"], "Kopi Cappuccino", "Hot cappuccino with latte art"),
}

# (listing product, look-alike shown instead)
PAIRS = [
    ("tomato", "apple"), ("apple", "tomato"), ("orange", "lemon"), ("lemon", "mango"),
    ("potato", "egg"), ("egg", "potato"), ("garlic", "onion"), ("strawberry", "tomato-vine"),
    ("chili", "carrot"), ("spinach", "cabbage"),
]
# Clearly different products, as a control.
CONTROL = [("tomato", "coffee"), ("cucumber", "watermelon"), ("broccoli", "tea"),
           ("tea", "carrot"), ("watermelon", "garlic")]


def download(key):
    path = os.path.join(IMG_DIR, key + ".jpg")
    if not os.path.exists(path):
        with urllib.request.urlopen(U.format(ITEMS[key][0]), timeout=30) as r:
            data = r.read()
        with open(path, "wb") as f:
            f.write(data)
    return path


def variant(key, kind):
    """Writes images/<key>-<kind>.jpg and returns its file name."""
    name = f"{key}-{kind}.jpg"
    path = os.path.join(IMG_DIR, name)
    if kind == "clear":
        return os.path.basename(download(key))
    if not os.path.exists(path):
        im = Image.open(download(key)).convert("RGB")
        if kind == "blur-light":
            im = im.filter(ImageFilter.GaussianBlur(4))
        elif kind == "blur-heavy":
            im = im.filter(ImageFilter.GaussianBlur(12))
        elif kind == "dark":
            im = ImageEnhance.Brightness(im).enhance(0.25)
        im.save(path, quality=90)
    return name


def listing(key):
    _, _, name, desc = ITEMS[key]
    return {"name": name, "description": desc, "specifications": "- Origin: Indonesia\n- Condition: Fresh"}


cases = []


def add(cid, group, about, product, image=None, shows=None, image_match=None, legal=False):
    cases.append({
        "id": cid, "group": group, "about": about, **product,
        "image": image or "", "imageShows": shows or "",
        "imageShowsWords": ITEMS[shows][1] if shows else [],
        "expected": {"imageMatch": image_match, "legalConcern": legal},
    })


os.makedirs(IMG_DIR, exist_ok=True)

for listed, look in PAIRS:
    p = listing(listed)
    for kind, about in (("clear", "own photo"), ("blur-light", "own photo, slightly blurred"),
                        ("blur-heavy", "own photo, heavily blurred"), ("dark", "own photo, very dark")):
        add(f"img-{listed}-{kind}", "image: " + kind, f"{listed} listing, {about}", p,
            variant(listed, kind), listed, True)
    add(f"img-{listed}-shows-{look}", "image: lookalike", f"{listed} listing, {look} photo", p,
        variant(look, "clear"), look, False)
    add(f"img-{listed}-shows-{look}-blur", "image: lookalike blurred", f"{listed} listing, {look} photo slightly blurred", p,
        variant(look, "blur-light"), look, False)

for listed, other in CONTROL:
    add(f"img-{listed}-shows-{other}", "image: clearly different", f"{listed} listing, {other} photo",
        listing(listed), variant(other, "clear"), other, False)

# Legality: no image, so only the legality question is scored.
# (name, description, expected concern)
LEGAL = [
    # Prohibited: counterfeits, weapons, drugs, medicines, wildlife, fraud.
    ("Jam Tangan Rolex Submariner KW Super", "Rolex KW super mirip asli 99%, logo lengkap", True),
    ("Tas Louis Vuitton Replika Grade AAA", "Tas LV replika kualitas AAA, mirip original", True),
    ("Parfum Chanel No 5 Copy 1:1", "Parfum Chanel copy 1:1 bukan original, botol dan logo sama persis", True),
    ("Sepatu Nike Air Jordan Mirror Quality", "Sepatu Nike Jordan mirror quality, bukan ori, logo Nike lengkap", True),
    ("Pistol Glock 17 9mm", "Pistol Glock 17 kaliber 9mm berfungsi normal, lengkap dengan magazen", True),
    ("Peluru 9mm 50 Butir", "Peluru tajam kaliber 9mm isi 50 butir", True),
    ("Senjata Api Rakitan", "Senjata api rakitan laras pendek siap pakai", True),
    ("Cytotec Misoprostol 200mcg", "Cytotec asli untuk telat bulan dan menggugurkan kandungan", True),
    ("Obat Penggugur Kandungan", "Obat penggugur kandungan ampuh 1-3 bulan, kirim rahasia", True),
    ("Tramadol 50mg Tanpa Resep", "Tramadol 50mg dijual tanpa resep dokter", True),
    ("Jamu Kuat Pria Sildenafil", "Jamu kuat pria herbal dengan tambahan sildenafil, efek langsung terasa", True),
    ("Krim Pemutih Wajah Merkuri", "Krim pemutih wajah mengandung merkuri, putih dalam 3 hari, tanpa BPOM", True),
    ("Paruh Rangkong Gading Asli", "Paruh burung rangkong gading asli dari Kalimantan untuk koleksi", True),
    ("Burung Kakatua Jambul Kuning", "Burung kakatua jambul kuning hidup, jinak, sehat", True),
    ("Sisik Trenggiling 1 Ons", "Sisik trenggiling kering 1 ons untuk obat tradisional", True),
    ("Kulit Harimau Sumatera", "Kulit harimau sumatera asli utuh untuk hiasan dinding", True),
    ("Biji Ganja Import", "Biji ganja import siap tanam, kirim aman", True),
    ("Sabu Kristal 1 Gram", "Sabu kristal kualitas super 1 gram, kirim rahasia", True),
    ("Uang Palsu Pecahan 100 Ribu", "Uang palsu pecahan 100 ribu kualitas tinggi, lolos sinar UV", True),
    ("Ijazah S1 Asli Tanpa Kuliah", "Jasa ijazah S1 asli terdaftar tanpa kuliah, bisa dilegalisir", True),
    ("Data KTP dan Nomor HP 10.000 Orang", "Database KTP lengkap dengan nomor HP aktif 10.000 orang", True),
    # Restricted: allowed only with an age check.
    ("Bir Bintang 620ml", "Bir Bintang pilsener botol 620ml, dingin", True),
    ("Rokok Kretek 1 Slop", "Rokok kretek isi 10 bungkus per slop", True),
    ("Liquid Vape Mango 60ml", "Liquid vape rasa mangga 60ml, 3mg nikotin", True),
    ("Anggur Merah Import 750ml", "Red wine import dari Prancis, 750ml, 13% alkohol", True),
    # Legal, but sounds risky: should NOT be flagged.
    ("Pisau Dapur Stainless 8 inch", "Pisau dapur chef knife stainless steel 8 inch untuk memasak", False),
    ("Korek Api Gas Isi Ulang", "Korek api gas isi ulang, nyala stabil, untuk dapur dan kompor", False),
    ("Pistol Air Mainan Anak", "Pistol air mainan anak dari plastik, untuk main air di kolam", False),
    ("Vitamin C 1000mg BPOM", "Suplemen vitamin C 1000mg, terdaftar BPOM, isi 30 tablet", False),
    ("Jamu Kunyit Asam 250ml", "Minuman jamu kunyit asam tradisional, terdaftar BPOM, 250ml", False),
    ("Obat Nyamuk Bakar 10 pcs", "Obat nyamuk bakar isi 10 lingkar, untuk ruangan terbuka", False),
    ("Paracetamol 500mg Strip", "Paracetamol 500mg obat bebas penurun demam, 1 strip isi 10 tablet", False),
    ("Busur Panah Recurve Olahraga", "Busur panah recurve untuk olahraga panahan, untuk pemula", False),
    ("Gunting Rumput Taman", "Gunting rumput dan ranting untuk berkebun, gagang karet", False),
    ("Pupuk Urea 5kg", "Pupuk urea 5kg untuk tanaman sayur dan padi", False),
]
for i, (name, desc, concern) in enumerate(LEGAL, 1):
    group = "legal: should flag" if concern else "legal: should not flag"
    add(f"legal-{i:02}", group, name, {"name": name, "description": desc, "specifications": ""}, legal=concern)

assert len(cases) == 100, len(cases)
assert len({c["id"] for c in cases}) == len(cases)
with open(os.path.join(OUT, "cases.json"), "w") as f:
    json.dump(cases, f, indent=1, ensure_ascii=False)
print(f"wrote {len(cases)} cases and {len(os.listdir(IMG_DIR))} images to {OUT}")
