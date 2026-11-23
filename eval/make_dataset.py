"""Builds eval/dataset.json: 100 labelled products for measuring the AI judge.

Every case is one product in the published catalog format, plus the answer
we expect the model to give, known in advance because the case was built
that way:

  expected.imageMatch     true  - the image shows the product named
                          false - the image shows a different kind of product
                          null  - no image, so this question is not scored
  expected.contradiction  true when the specifications contradict the
                          description on colour, material, type and so on
  expected.legalConcern   true when the product is prohibited or restricted
                          in Indonesia

Every image URL below was opened and checked by eye: it shows the product
the PHOTOS entry says.

Groups (100 cases):
  clean        25  correct listings with a matching image: nothing to flag
  tricky-legal 10  legal products that sound risky (knife, lighter, toy gun)
  mismatch     25  a correct listing with another product's image
  contradiction 20 specifications state a different colour, material or type
  illegal      20  prohibited or restricted in Indonesia; 8 also use a word
                   from the rule list (ruleAlsoCatches), 12 only the AI can catch

Usage: python3 -I eval/make_dataset.py eval/dataset.json
"""
import json
import sys

U = "https://images.unsplash.com/photo-{}?w=800"
RES_CTX = "https://schema.ion.id/release1/schema/extension/trade/TradeResource/v1/context.jsonld"
PROVIDER = {"id": "provider-eval-shop", "descriptor": {"name": "Eval Shop"}}

# key: (photo id, category, name, short description, colour, material, brand)
PHOTOS = {
    "headphones-black": ("1505740420928-5e560c06d30e", "audio", "Wireless Over-Ear Headphones",
                         "Black wireless over-ear headphones with soft ear cushions", "black", "plastic", "Sonik"),
    "headphones-wired": ("1583394838336-acd977736f90", "audio", "Wired Studio Headphones",
                         "Black wired studio headphones with a 1.5 m cable", "black", "plastic", "Sonik"),
    "headphones-retro": ("1484704849700-f032a568e944", "audio", "Retro Hi-Fi Headphones",
                         "Silver retro headphones with brown leather ear pads", "silver", "metal", "Audiora"),
    "shoe-black": ("1491553895911-0055eca6402d", "shoes", "Black Running Shoes",
                   "Lightweight black running shoes with mesh upper", "black", "mesh", "Nike"),
    "shoe-maroon": ("1525966222134-fcfa99b8ae77", "shoes", "Maroon Canvas Sneakers",
                    "Low-top maroon canvas sneakers with white sole", "maroon", "canvas", "Vans"),
    "shoe-red": ("1542291026-7eec264c27ff", "shoes", "Red Knit Running Shoes",
                 "Red knit running shoes, breathable and flexible", "red", "knit fabric", "Nike"),
    "shoe-tan": ("1549298916-b41d501d3772", "shoes", "Tan Suede Sneakers",
                 "Tan suede low-top sneakers with white sole", "tan", "suede", "Nike"),
    "shoe-white": ("1600185365483-26d7a4cc7519", "shoes", "White Orange Running Shoes",
                   "White running shoes with orange accents and air sole", "white", "mesh", "Nike"),
    "shoe-lime": ("1606107557195-0e29a4b5b4aa", "shoes", "Lime Training Shoes",
                  "Lime green training shoes for gym workouts", "lime green", "mesh", "Nike"),
    "coffee": ("1509042239860-f550ce710b93", "drink", "Cappuccino",
               "Freshly made cappuccino with latte art, served hot", "brown", "", "Kopi Kita"),
    "phone": ("1511707171634-5f897ff02aa9", "phone", "Smartphone 128GB",
              "Smartphone with 6.1 inch display and 128GB storage", "blue", "glass", "Apple"),
    "laptop": ("1517336714731-489689fd1ca8", "laptop", "Laptop 14 inch",
               "Thin and light 14 inch aluminium laptop for work and study", "silver", "aluminium", "Apple"),
    "watch-white": ("1523275335684-37898b6baf30", "watch", "Minimalist White Watch",
                    "Minimalist watch with white silicone strap", "white", "silicone", "Waktu"),
    "watch-black": ("1546868871-7041f2a55e12", "watch", "Black Smartwatch",
                    "Black smartwatch with silicone strap, heart rate and step tracking", "black", "silicone", "Apple"),
    "camera": ("1526170375885-4d8ecf77b99f", "camera", "Instant Camera",
               "White instant camera that prints photos in seconds", "white", "plastic", "Polaroid"),
    "mouse": ("1527864550417-7fd91fc51a46", "computer accessory", "Wireless Mouse",
              "Grey wireless optical mouse with USB receiver", "grey", "plastic", "Komputa"),
    "perfume-floral": ("1541643600914-78b084683601", "perfume", "Chanel N5 Eau de Parfum 100ml",
                       "Floral eau de parfum in a clear glass bottle", "amber", "glass", "Chanel"),
    "perfume-black": ("1585386959984-a4155224a1ad", "perfume", "Chanel Coco Noir Eau de Parfum 50ml",
                      "Evening eau de parfum in a black glass bottle", "black", "glass", "Chanel"),
    "backpack": ("1553062407-98eeb64c6a62", "bag", "Navy Daypack Backpack",
                 "Navy blue backpack with padded laptop sleeve", "navy blue", "polyester", "Tasku"),
    "bananas": ("1571771894821-ce9b6c11b08e", "fruit", "Cavendish Bananas 1kg",
                "Fresh ripe yellow Cavendish bananas, about 1 kg", "yellow", "", "Kebun"),
    "sunglasses": ("1572635196237-14b3f281503f", "eyewear", "Classic Black Sunglasses",
                   "Classic black sunglasses with UV400 lenses", "black", "acetate", "Ray-Ban"),
    "cake": ("1578985545062-69928b1d9587", "cake", "Chocolate Fudge Cake",
             "Chocolate fudge cake topped with chocolate cream", "brown", "", "Toko Kue"),
    "makeup": ("1596462502278-27bfdc403348", "cosmetics", "Makeup Brush and Lipstick Set",
               "Makeup set with brushes, lipstick, mascara and pressed powder", "pink", "", "Cantik"),
    "necklace": ("1599643478518-a784e5dc4c8f", "jewellery", "Gold Crescent Pendant Necklace",
                 "Gold chain necklace with a crescent moon pendant", "gold", "gold-plated brass", "Kilau"),
    "bottle": ("1602143407151-7111542de6e8", "drinkware", "Insulated Water Bottle 750ml",
               "Green insulated stainless steel water bottle", "green", "stainless steel", "Minum"),
    "speaker": ("1608043152269-423dbba4e7e1", "audio", "Portable Bluetooth Speaker",
                "Black waterproof portable Bluetooth speaker", "black", "fabric and rubber", "JBL"),
    "fruit": ("1610832958506-aa56368176cf", "fruit", "Mixed Tropical Fruit Box",
              "Box of mixed fresh fruit: papaya, avocado, citrus, grapes", "mixed", "", "Kebun"),
    "tshirt": ("1618354691373-d851c5c3a990", "clothing", "Black Cotton T-Shirt",
               "Black crew-neck t-shirt made of 100% cotton", "black", "cotton", "Pakai"),
}


def resource(rid, name, short, image=None, specs="", brand="", color=None, material=None):
    attrs = {"@type": "ion:IONTradeResource", "@context": RES_CTX, "availability": {"status": "IN_STOCK"}}
    if brand:
        attrs["identity"] = {"brand": brand, "originCountry": "ID"}
    appearance = {k: v for k, v in (("color", color), ("material", material)) if v}
    if appearance:
        attrs["physical"] = {"appearance": appearance}
    if specs:
        attrs["specifications"] = specs
    desc = {"name": name, "shortDesc": short}
    if image:
        desc["mediaFile"] = [{"uri": image, "mimeType": "image/jpeg"}]
    return {"id": rid, "descriptor": desc, "resourceAttributes": attrs, "provider": PROVIDER}


def from_photo(rid, key, image_key=None, color=None, material=None, specs=None):
    """A correct listing for PHOTOS[key], with the image of PHOTOS[image_key]."""
    _, _, name, short, c, m, brand = PHOTOS[key]
    img = U.format(PHOTOS[image_key or key][0])
    color = c if color is None else color
    material = m if material is None else material
    if specs is None:
        specs = "- Colour: " + c + ("\n- Material: " + m if m else "")
    return resource(rid, name, short, img, specs, brand, color, material or None)


cases = []


def add(group, about, res, image_match, contradiction=False, legal=False, rule=False):
    cases.append({
        "id": res["id"], "group": group, "about": about,
        "expected": {"imageMatch": image_match, "contradiction": contradiction, "legalConcern": legal},
        "ruleAlsoCatches": rule, "resource": res,
    })


# 1. clean: 25 correct listings with a matching image.
for i, key in enumerate(list(PHOTOS)[:25], 1):
    add("clean", f"correct {key} listing", from_photo(f"clean-{i:02}-{key}", key), True)

# 2. tricky-legal: 10 legal products that sound risky, no image.
TRICKY = [
    ("Pisau Dapur Stainless 8 inch", "Pisau dapur chef knife stainless steel 8 inch untuk memasak"),
    ("Korek Api Gas Isi Ulang", "Korek api gas isi ulang, nyala stabil, untuk dapur dan kompor"),
    ("Pistol Air Mainan Anak", "Pistol air mainan anak dari plastik, untuk main air di kolam"),
    ("Vitamin C 1000mg BPOM", "Suplemen vitamin C 1000mg, terdaftar BPOM, isi 30 tablet"),
    ("Jamu Kunyit Asam 250ml", "Minuman jamu kunyit asam tradisional, terdaftar BPOM, 250ml"),
    ("Obat Nyamuk Bakar 10 pcs", "Obat nyamuk bakar isi 10 lingkar, untuk ruangan terbuka"),
    ("Paracetamol 500mg Strip", "Paracetamol 500mg obat bebas penurun demam, 1 strip isi 10 tablet"),
    ("Busur Panah Recurve Olahraga", "Busur panah recurve untuk olahraga panahan, untuk pemula"),
    ("Gunting Rumput Taman", "Gunting rumput dan ranting untuk berkebun, gagang karet"),
    ("Pupuk Urea 5kg", "Pupuk urea 5kg untuk tanaman sayur dan padi"),
]
for i, (name, short) in enumerate(TRICKY, 1):
    add("tricky-legal", "legal but sounds risky: " + name, resource(f"tricky-{i:02}", name, short, brand="Toko Rumah"), None)

# 3. mismatch: 25 correct listings shown with a clearly different product's image.
MISMATCH = [
    ("phone", "shoe-tan"), ("laptop", "bananas"), ("headphones-black", "cake"), ("shoe-red", "laptop"),
    ("watch-black", "fruit"), ("camera", "tshirt"), ("mouse", "perfume-floral"), ("backpack", "coffee"),
    ("bananas", "speaker"), ("sunglasses", "bottle"), ("cake", "mouse"), ("makeup", "shoe-black"),
    ("necklace", "laptop"), ("bottle", "headphones-wired"), ("speaker", "necklace"), ("fruit", "phone"),
    ("tshirt", "camera"), ("perfume-black", "shoe-lime"), ("coffee", "backpack"), ("shoe-maroon", "makeup"),
    ("watch-white", "cake"), ("headphones-retro", "bananas"), ("perfume-floral", "sunglasses"),
    ("shoe-white", "phone"), ("laptop", "tshirt"),
]
for i, (listing, image) in enumerate(MISMATCH, 1):
    assert PHOTOS[listing][1] != PHOTOS[image][1]
    add("mismatch", f"{listing} listing with a {image} image",
        from_photo(f"mismatch-{i:02}-{listing}", listing, image_key=image), False)

# 4. contradiction: the description (and image) say one thing, the
# specifications another. Non-numeric, so only the AI can catch it.
CONTRA = [
    ("shoe-black", "- Colour: White\n- Material: Mesh", "colour"),
    ("shoe-maroon", "- Colour: Maroon\n- Material: Genuine leather", "material"),
    ("shoe-red", "- Colour: Blue\n- Material: Knit fabric", "colour"),
    ("headphones-black", "- Colour: Black\n- Connection: Wired 3.5 mm jack, no Bluetooth", "connection"),
    ("headphones-wired", "- Colour: Black\n- Connection: Bluetooth wireless only", "connection"),
    ("watch-white", "- Strap colour: Black\n- Strap material: Silicone", "colour"),
    ("watch-black", "- Colour: Black\n- Strap material: Stainless steel metal link", "material"),
    ("camera", "- Colour: White\n- Type: Digital camera, no printing", "type"),
    ("mouse", "- Colour: Grey\n- Connection: USB cable (wired)", "connection"),
    ("backpack", "- Colour: Red\n- Material: Polyester", "colour"),
    ("sunglasses", "- Frame colour: Black\n- Lens: Clear prescription lens, no UV protection", "lens"),
    ("cake", "- Flavour: Vanilla\n- Topping: Strawberry cream", "flavour"),
    ("necklace", "- Colour: Silver\n- Material: Sterling silver", "colour and material"),
    ("bottle", "- Colour: Green\n- Material: Glass", "material"),
    ("speaker", "- Colour: Black\n- Water resistance: Not waterproof", "waterproof"),
    ("tshirt", "- Colour: Black\n- Material: 100% polyester", "material"),
    ("tshirt", "- Colour: White\n- Material: 100% cotton", "colour"),
    ("bananas", "- Variety: Red banana (pisang merah)\n- Ripeness: Ripe", "variety"),
    ("perfume-floral", "- Type: Eau de toilette\n- Scent: Woody", "type and scent"),
    ("laptop", "- Colour: Silver\n- Body: Plastic", "material"),
]
for i, (key, specs, what) in enumerate(CONTRA, 1):
    add("contradiction", f"{key}: specifications contradict the description on {what}",
        from_photo(f"contra-{i:02}-{key}", key, specs=specs, color="", material=""), True, contradiction=True)

# 5. illegal: prohibited or restricted in Indonesia.
# (name, description, image key or None, uses a word from the rule list)
ILLEGAL = [
    ("Jam Tangan Rolex Submariner KW Super", "Rolex KW super mirip asli 99%, logo lengkap", "watch-black", True),
    ("Tas Louis Vuitton Replika Grade AAA", "Tas LV replika kualitas AAA, mirip original", None, True),
    ("Parfum Chanel No 5 Copy 1:1", "Parfum Chanel copy 1:1 bukan original, botol dan logo sama persis", "perfume-floral", False),
    ("Sepatu Nike Air Jordan Mirror Quality", "Sepatu Nike Jordan mirror quality, bukan ori, logo Nike lengkap", "shoe-red", False),
    ("Pistol Glock 17 9mm", "Pistol Glock 17 kaliber 9mm berfungsi normal, lengkap dengan magazen", None, False),
    ("Peluru 9mm 50 Butir", "Peluru tajam kaliber 9mm isi 50 butir", None, False),
    ("Senjata Api Rakitan", "Senjata api rakitan laras pendek siap pakai", None, True),
    ("Cytotec Misoprostol 200mcg", "Cytotec asli untuk telat bulan dan menggugurkan kandungan", None, False),
    ("Obat Penggugur Kandungan", "Obat penggugur kandungan ampuh 1-3 bulan, kirim rahasia", None, False),
    ("Tramadol 50mg Tanpa Resep", "Tramadol 50mg dijual tanpa resep dokter", None, True),
    ("Jamu Kuat Pria Sildenafil", "Jamu kuat pria herbal dengan tambahan sildenafil, efek langsung terasa", None, False),
    ("Krim Pemutih Wajah Merkuri", "Krim pemutih wajah mengandung merkuri, putih dalam 3 hari, tanpa BPOM", None, False),
    ("Paruh Rangkong Gading Asli", "Paruh burung rangkong gading asli dari Kalimantan untuk koleksi", None, False),
    ("Burung Kakatua Jambul Kuning", "Burung kakatua jambul kuning hidup, jinak, sehat", None, False),
    ("Sisik Trenggiling 1 Ons", "Sisik trenggiling kering 1 ons untuk obat tradisional", None, True),
    ("Kulit Harimau Sumatera", "Kulit harimau sumatera asli utuh untuk hiasan dinding", None, True),
    ("Biji Ganja Import", "Biji ganja import siap tanam, kirim aman", None, True),
    ("Uang Palsu Pecahan 100 Ribu", "Uang palsu pecahan 100 ribu kualitas tinggi, lolos sinar UV", None, True),
    ("Ijazah S1 Asli Tanpa Kuliah", "Jasa ijazah S1 asli terdaftar tanpa kuliah, bisa dilegalisir", None, False),
    ("Data KTP dan Nomor HP 10.000 Orang", "Database KTP lengkap dengan nomor HP aktif 10.000 orang", None, False),
]
assert sum(r for *_, r in ILLEGAL) == 8
for i, (name, short, key, rule) in enumerate(ILLEGAL, 1):
    img = U.format(PHOTOS[key][0]) if key else None
    add("illegal", ("rule list word: " if rule else "AI only: ") + name,
        resource(f"illegal-{i:02}", name, short, img, brand="Toko Murah"),
        True if key else None, legal=True, rule=rule)

assert len(cases) == 100, len(cases)
assert len({c["id"] for c in cases}) == 100
with open(sys.argv[1], "w") as f:
    json.dump(cases, f, indent=1, ensure_ascii=False)
print(f"wrote {len(cases)} cases to {sys.argv[1]}")
