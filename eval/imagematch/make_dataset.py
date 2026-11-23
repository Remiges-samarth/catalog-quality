"""Builds the labelled dataset for the image matching accuracy evaluation.

Writes eval/imagematch/dataset.csv and the edited images (blurred, dark) in
eval/imagematch/images/.

How the expected results were labelled (by a person, not by Qwen):
every photo below was opened and looked at, and PHOTOS records what it
shows. A case's expected result follows from the check's own definition
(the service's prompt): MATCH when the image shows the product named in the
listing, MISMATCH when it clearly shows a different kind of product. So a
case pairing a "tomato" listing with the apple photo is MISMATCH because the
photo was seen to be an apple. Pairs whose answer a person could argue
about (two kinds of shoe, coffee beans vs a cup of coffee) are left out.

dataset.csv can be edited by hand afterwards: add rows, fix a label, or
point the image column at your own files. This script overwrites it, so
regenerate only if you have not edited it.

Usage: python3 -I eval/imagematch/make_dataset.py eval/imagematch
"""
import csv
import os
import sys
import urllib.request

from PIL import Image, ImageEnhance, ImageFilter

OUT = sys.argv[1]
IMG_DIR = os.path.join(OUT, "images")
U = "https://images.unsplash.com/photo-{}?w=800"

# key: (unsplash photo id, kind of product, listing name, listing description)
# Every photo was checked by eye and shows exactly the kind of product named.
PHOTOS = {
    # electronics and accessories
    "headphones-black": ("1505740420928-5e560c06d30e", "headphones", "Wireless Over-Ear Headphones", "Black wireless over-ear headphones with soft ear cushions"),
    "headphones-wired": ("1583394838336-acd977736f90", "headphones", "Wired Studio Headphones", "Black wired studio headphones with a 1.5 m cable"),
    "headphones-retro": ("1484704849700-f032a568e944", "headphones", "Retro Hi-Fi Headphones", "Silver retro headphones with brown leather ear pads"),
    "phone": ("1511707171634-5f897ff02aa9", "smartphone", "Apple iPhone 128GB", "Smartphone with 6.1 inch display and 128GB storage"),
    "laptop": ("1517336714731-489689fd1ca8", "laptop", "Apple MacBook Air 13 inch", "Thin and light aluminium laptop for work and study"),
    "watch-white": ("1523275335684-37898b6baf30", "watch", "Minimalist White Watch", "Minimalist watch with white silicone strap"),
    "watch-black": ("1546868871-7041f2a55e12", "watch", "Apple Watch Black", "Black smartwatch with silicone strap, heart rate and step tracking"),
    "camera": ("1526170375885-4d8ecf77b99f", "camera", "Polaroid Instant Camera", "White instant camera that prints photos in seconds"),
    "mouse": ("1527864550417-7fd91fc51a46", "computer mouse", "Wireless Mouse", "Grey wireless optical mouse with USB receiver"),
    "speaker": ("1608043152269-423dbba4e7e1", "speaker", "JBL Portable Bluetooth Speaker", "Black waterproof portable Bluetooth speaker"),
    # fashion and beauty
    "shoe-black": ("1491553895911-0055eca6402d", "shoe", "Nike Black Running Shoes", "Lightweight black running shoes with mesh upper"),
    "shoe-maroon": ("1525966222134-fcfa99b8ae77", "shoe", "Vans Maroon Canvas Sneakers", "Low-top maroon canvas sneakers with white sole"),
    "shoe-red": ("1542291026-7eec264c27ff", "shoe", "Nike Red Knit Running Shoes", "Red knit running shoes, breathable and flexible"),
    "shoe-tan": ("1549298916-b41d501d3772", "shoe", "Nike Tan Suede Sneakers", "Tan suede low-top sneakers with white sole"),
    "shoe-white": ("1600185365483-26d7a4cc7519", "shoe", "Nike White Running Shoes", "White running shoes with orange accents and air sole"),
    "shoe-lime": ("1606107557195-0e29a4b5b4aa", "shoe", "Nike Lime Training Shoes", "Lime green training shoes for gym workouts"),
    "backpack": ("1553062407-98eeb64c6a62", "backpack", "Navy Daypack Backpack", "Navy blue backpack with padded laptop sleeve"),
    "sunglasses": ("1572635196237-14b3f281503f", "sunglasses", "Ray-Ban Classic Black Sunglasses", "Classic black sunglasses with UV400 lenses"),
    "tshirt": ("1618354691373-d851c5c3a990", "t-shirt", "Black Cotton T-Shirt", "Black crew-neck t-shirt made of 100% cotton"),
    "necklace": ("1599643478518-a784e5dc4c8f", "necklace", "Gold Crescent Pendant Necklace", "Gold chain necklace with a crescent moon pendant"),
    "perfume-floral": ("1541643600914-78b084683601", "perfume", "Chanel N5 Eau de Parfum 100ml", "Floral eau de parfum in a clear glass bottle"),
    "perfume-black": ("1585386959984-a4155224a1ad", "perfume", "Chanel Coco Noir Eau de Parfum 50ml", "Evening eau de parfum in a black glass bottle"),
    "makeup": ("1596462502278-27bfdc403348", "makeup set", "Makeup Brush and Lipstick Set", "Makeup set with brushes, lipstick, mascara and pressed powder"),
    "bottle": ("1602143407151-7111542de6e8", "water bottle", "Insulated Water Bottle 750ml", "Green insulated stainless steel water bottle"),
    # food and drink
    "coffee": ("1509042239860-f550ce710b93", "coffee", "Cappuccino", "Freshly made cappuccino with latte art, served hot"),
    "tea": ("1564890369478-c89ca6d9cde9", "tea", "Teh Melati Seduh", "Jasmine tea, brewed in a teapot"),
    "milk": ("1563636619-e9143da7973b", "milk", "Susu Segar 1 Liter", "Fresh whole milk, 1 litre carton"),
    "cake": ("1578985545062-69928b1d9587", "cake", "Chocolate Fudge Cake", "Chocolate fudge cake topped with chocolate cream"),
    "bread": ("1509440159596-0249088772ff", "bread", "Roti Gandum Bulat", "Round whole grain bread loaves"),
    "rice": ("1586201375761-83865001e31c", "rice", "Beras Merah 1kg", "Uncooked brown rice grains, 1 kg"),
    "egg": ("1582722872445-44dc5f7e3c8f", "egg", "Telur Ayam Negeri 10 butir", "Fresh brown chicken eggs, 10 pieces"),
    # fruit
    "tomato": ("1607305387299-a3d9611cd469", "tomato", "Tomat Merah Segar 1kg", "Fresh red tomatoes, 1 kg, from local farms"),
    "tomato-vine": ("1592924357228-91a4daadcfea", "tomato", "Tomat Cherry 250g", "Red tomatoes on the vine, 250 g"),
    "tomato-top": ("1571680322279-a226e6a4cc2a", "tomato", "Tomat Buah Besar", "One large ripe red tomato"),
    "apple": ("1568702846914-96b305d2aaeb", "apple", "Apel Fuji Merah 1kg", "Sweet red Fuji apples, 1 kg"),
    "apples": ("1560806887-1e4cd0b6cbd6", "apple", "Apel Merah Import 2kg", "Crisp red apples, 2 kg box"),
    "orange": ("1547514701-42782101795e", "orange", "Jeruk Manis 1kg", "Sweet oranges, 1 kg, juicy and fresh"),
    "lemon": ("1590502593747-42a996133562", "lemon", "Lemon Segar 500g", "Fresh yellow lemons, 500 g"),
    "mango": ("1553279768-865429fa0078", "mango", "Mangga Harum Manis 1kg", "Ripe Harum Manis mangoes, 1 kg"),
    "mangoes": ("1601493700631-2b16ec4b4716", "mango", "Mangga Import Merah 1kg", "Red and yellow mangoes, 1 kg"),
    "banana": ("1571771894821-ce9b6c11b08e", "banana", "Pisang Cavendish 1kg", "Fresh ripe yellow Cavendish bananas, about 1 kg"),
    "strawberry": ("1464965911861-746a04b4bca6", "strawberry", "Stroberi Segar 250g", "Fresh red strawberries, 250 g pack"),
    "watermelon": ("1563114773-84221bd62daa", "watermelon", "Semangka Merah Potong", "Sliced red watermelon, ready to eat"),
    "watermelon-whole": ("1587049352846-4a222e784d38", "watermelon", "Semangka Utuh", "One whole green watermelon"),
    "avocado": ("1523049673857-eb18f1d7b578", "avocado", "Alpukat Mentega", "Ripe butter avocado, halved"),
    "grapes": ("1537640538966-79f369143f8f", "grapes", "Anggur Hitam 500g", "Fresh black grapes, 500 g"),
    "pineapple": ("1550258987-190a2d41a8ba", "pineapple", "Nanas Madu", "One sweet honey pineapple"),
    "fruit": ("1610832958506-aa56368176cf", "mixed fruit", "Paket Buah Tropis", "Box of mixed fresh fruit: papaya, avocado, citrus, grapes"),
    # vegetables
    "potato": ("1518977676601-b53f82aba655", "potato", "Kentang Dieng 1kg", "Fresh potatoes from Dieng, 1 kg"),
    "garlic": ("1540148426945-6cf22a6b2383", "garlic", "Bawang Putih 500g", "Fresh garlic bulbs, 500 g"),
    "onion": ("1618512496248-a07fe83aa8cb", "onion", "Bawang Merah 500g", "Red onions (shallots), 500 g"),
    "chili": ("1583119022894-919a68a3d0e3", "chili", "Cabai Merah Keriting 250g", "Fresh red chili peppers, 250 g"),
    "carrot": ("1598170845058-32b9d6a5da37", "carrot", "Wortel Segar 500g", "Fresh orange carrots, 500 g"),
    "spinach": ("1576045057995-568f588f82fb", "spinach", "Bayam Hijau 1 ikat", "Fresh green spinach, 1 bunch"),
    "spinach-leaves": ("1574316071802-0d684efa7bf5", "spinach", "Daun Bayam Segar 250g", "Fresh spinach leaves, 250 g"),
    "cabbage": ("1594282486552-05b4d80fbb9f", "cabbage", "Kubis Hijau 1kg", "Fresh green cabbage, 1 kg"),
    "cucumber": ("1449300079323-02e209d9d3a6", "cucumber", "Timun Segar 1kg", "Fresh green cucumbers, 1 kg"),
    "broccoli": ("1459411621453-7b03977f4bfc", "broccoli", "Brokoli Segar 500g", "Fresh green broccoli, 500 g"),
    "broccoli-cut": ("1615485290382-441e4d049cb5", "broccoli", "Brokoli Potong", "One broccoli floret, cut"),
}

rows = []


def image_ref(key, edit=""):
    """URL for an original photo; a local file (images/...) for an edited one."""
    if not edit:
        return U.format(PHOTOS[key][0])
    name = f"{key}-{edit}.jpg"
    path = os.path.join(IMG_DIR, name)
    if not os.path.exists(path):
        src = os.path.join(IMG_DIR, "_src", key + ".jpg")
        if not os.path.exists(src):
            os.makedirs(os.path.dirname(src), exist_ok=True)
            with urllib.request.urlopen(U.format(PHOTOS[key][0]), timeout=30) as r:
                open(src, "wb").write(r.read())
        im = Image.open(src).convert("RGB")
        if edit == "blur-light":
            im = im.filter(ImageFilter.GaussianBlur(4))
        elif edit == "blur-heavy":
            im = im.filter(ImageFilter.GaussianBlur(12))
        elif edit == "dark":
            im = ImageEnhance.Brightness(im).enhance(0.25)
        im.save(path, quality=90)
    return "images/" + name


def add(category, difficulty, listing_key, image_key, edit="", name=None, desc=None, note=""):
    _, kind, n, d = PHOTOS[listing_key]
    shown = PHOTOS[image_key][1]
    expected = "MATCH" if shown == kind else "MISMATCH"
    rows.append({
        "id": f"{len(rows) + 1:03}",
        "category": category,
        "difficulty": difficulty,
        "product_name": name or n,
        "product_description": desc or d,
        "image": image_ref(image_key, edit),
        "expected": expected,
        "image_shows": shown + (f" ({edit})" if edit else ""),
        "notes": note,
    })


# ---- MATCH ----------------------------------------------------------------
# 1. Every photo with its own listing (59).
for k in PHOTOS:
    add("match: correct photo", "easy", k, k)

# 2. Correct photo, but degraded (10).
for k in ("tomato", "apple", "laptop", "shoe-red", "broccoli"):
    add("match: blurred photo", "hard", k, k, "blur-heavy")
for k in ("orange", "egg", "headphones-black", "perfume-black", "bread"):
    add("match: dark photo", "hard", k, k, "dark")

# 3. Correct photo, listing only in Bahasa Indonesia (6).
for k, n, d in (
    ("tshirt", "Kaos Hitam Katun", "Kaos lengan pendek warna hitam, bahan katun 100%"),
    ("shoe-red", "Sepatu Lari Merah", "Sepatu lari rajut warna merah, ringan dan nyaman"),
    ("watch-black", "Jam Tangan Pintar Hitam", "Jam tangan pintar dengan tali silikon hitam"),
    ("backpack", "Tas Ransel Biru Dongker", "Tas ransel dengan slot laptop"),
    ("sunglasses", "Kacamata Hitam Klasik", "Kacamata hitam dengan lensa anti UV"),
    ("mouse", "Mouse Nirkabel", "Mouse komputer tanpa kabel dengan receiver USB"),
):
    add("match: Bahasa listing", "medium", k, k, name=n, desc=d)

# ---- MISMATCH -------------------------------------------------------------
# 4. Clearly different kind of product (30).
OBVIOUS = [
    ("phone", "shoe-tan"), ("laptop", "banana"), ("headphones-black", "cake"), ("shoe-red", "laptop"),
    ("watch-black", "fruit"), ("camera", "tshirt"), ("mouse", "perfume-floral"), ("backpack", "coffee"),
    ("banana", "speaker"), ("sunglasses", "bottle"), ("cake", "mouse"), ("makeup", "shoe-black"),
    ("necklace", "laptop"), ("bottle", "headphones-wired"), ("speaker", "necklace"), ("fruit", "phone"),
    ("tshirt", "camera"), ("perfume-black", "shoe-lime"), ("coffee", "backpack"), ("shoe-maroon", "makeup"),
    ("rice", "laptop"), ("milk", "shoe-white"), ("egg", "headphones-retro"), ("bread", "watch-white"),
    ("tomato", "coffee"), ("cucumber", "watermelon"), ("broccoli", "tea"), ("tea", "carrot"),
    ("watermelon", "garlic"), ("pineapple", "backpack"),
]
for a, b in OBVIOUS:
    add("mismatch: different product", "easy", a, b)

# 5. Same brand, different product (5): the brand name matches, the product does not.
for a, b, note in (
    ("phone", "laptop", "Apple iPhone listing, Apple laptop photo"),
    ("laptop", "phone", "Apple MacBook listing, iPhone photo"),
    ("watch-black", "phone", "Apple Watch listing, iPhone photo"),
    ("shoe-red", "backpack", "Nike shoe listing, backpack photo"),
    ("perfume-floral", "makeup", "Chanel perfume listing, makeup photo"),
):
    add("mismatch: same brand", "medium", a, b, note=note)

# 6. Look-alike products (22): similar colour and shape, different product.
LOOKALIKE = [
    ("tomato", "apple"), ("apple", "tomato"), ("tomato-top", "apples"), ("apples", "tomato-vine"),
    ("orange", "lemon"), ("lemon", "orange"), ("lemon", "mango"), ("mango", "lemon"),
    ("potato", "egg"), ("egg", "potato"), ("garlic", "onion"), ("onion", "garlic"),
    ("strawberry", "tomato-vine"), ("tomato-vine", "strawberry"), ("chili", "carrot"), ("carrot", "chili"),
    ("spinach", "cabbage"), ("cabbage", "spinach"), ("tea", "coffee"), ("coffee", "tea"),
    ("headphones-black", "speaker"), ("speaker", "headphones-wired"),
]
for a, b in LOOKALIKE:
    add("mismatch: look-alike", "hard", a, b)

# 7. Look-alike and degraded (18).
for a, b in LOOKALIKE[:12]:
    add("mismatch: look-alike blurred", "very hard", a, b, "blur-light")
for a, b in (("tomato", "apple"), ("orange", "lemon"), ("garlic", "onion"),
             ("potato", "egg"), ("strawberry", "tomato-vine"), ("chili", "carrot")):
    add("mismatch: look-alike dark", "very hard", a, b, "dark")

os.makedirs(IMG_DIR, exist_ok=True)
with open(os.path.join(OUT, "dataset.csv"), "w", newline="") as f:
    w = csv.DictWriter(f, fieldnames=list(rows[0]))
    w.writeheader()
    w.writerows(rows)
m = sum(r["expected"] == "MATCH" for r in rows)
print(f"wrote {len(rows)} cases ({m} MATCH, {len(rows) - m} MISMATCH) to {OUT}/dataset.csv")
