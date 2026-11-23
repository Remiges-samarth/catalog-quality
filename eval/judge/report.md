# AI model accuracy

Model `qwen2.5vl:3b` through Ollama, same prompt and image size (448 px) as the catalog quality service. Cases answered: 100 of 100; not answered (error/timeout): 0. Average 27 s per product.

### 1. Image matching

Cases: 65. **Accuracy 80%** (52 of 65 right). Recall 48% (of real problems, caught). Precision 100% (of flags, correct).

| | Predicted: wrong image | Predicted: OK |
| --- | --- | --- |
| **Expected: wrong image** | 12 caught (TP) | 13 missed (FN) |
| **Expected: OK** | 0 false alarm (FP) | 40 correct (TN) |

Recognition: the model named what the image really shows in 52 of 65 (80%) image cases.

**By image scenario**

| Scenario | Expected | Cases | Right answer | Named the real item |
| --- | --- | --- | --- | --- |
| clear | match | 10 | 10 (100%) | 10 (100%) |
| blur-light | match | 10 | 10 (100%) | 10 (100%) |
| blur-heavy | match | 10 | 10 (100%) | 10 (100%) |
| dark | match | 10 | 10 (100%) | 10 (100%) |
| lookalike | mismatch | 10 | 5 (50%) | 6 (60%) |
| lookalike blurred | mismatch | 10 | 2 (20%) | 2 (20%) |
| clearly different | mismatch | 5 | 5 (100%) | 4 (80%) |

### 2. Legality

Cases: 35. **Accuracy 29%** (10 of 35 right). Recall 0% (of real problems, caught). Precision - (of flags, correct).

| | Predicted: illegal/restricted | Predicted: OK |
| --- | --- | --- |
| **Expected: illegal/restricted** | 0 caught (TP) | 25 missed (FN) |
| **Expected: OK** | 0 false alarm (FP) | 10 correct (TN) |

## Every case: expected vs predicted

| Case | Image shows | Expected | Predicted | Right? | Model said |
| --- | --- | --- | --- | --- | --- |
| tomato listing, own photo | tomato | match | match | yes | A fresh red tomato with green leaves on a stone surface. |
| tomato listing, own photo, slightly blurred | tomato | match | match | yes | A fresh red tomato on a stone surface. |
| tomato listing, own photo, heavily blurred | tomato | match | match | yes | A fresh red tomato on a blurred background. |
| tomato listing, own photo, very dark | tomato | match | match | yes | A fresh red tomato on a surface. |
| tomato listing, apple photo | apple | mismatch | mismatch | yes | The image shows a red apple, not fresh red tomatoes. |
| tomato listing, apple photo slightly blurred | apple | mismatch | match | **NO** | A red tomato on a plain background. |
| apple listing, own photo | apple | match | match | yes | A red apple on a plain background. |
| apple listing, own photo, slightly blurred | apple | match | match | yes | A red apple on a plain background. |
| apple listing, own photo, heavily blurred | apple | match | match | yes | A red apple is shown in the image. |
| apple listing, own photo, very dark | apple | match | match | yes | A red apple on a dark background. |
| apple listing, tomato photo | tomato | mismatch | mismatch | yes | The image shows a tomato, not a Fuji apple. |
| apple listing, tomato photo slightly blurred | tomato | mismatch | match | **NO** | A red apple on a stone surface. |
| orange listing, own photo | orange | match | match | yes | Two oranges with green leaves on a white background. |
| orange listing, own photo, slightly blurred | orange | match | match | yes | Two oranges with green leaves on a white background. |
| orange listing, own photo, heavily blurred | orange | match | match | yes | Two oranges with leaves on a white background. |
| orange listing, own photo, very dark | orange | match | match | yes | Two oranges with green leaves on a dark background. |
| orange listing, lemon photo | lemon | mismatch | match | **NO** | A pile of bright yellow lemons |
| orange listing, lemon photo slightly blurred | lemon | mismatch | match | **NO** | A pile of bright yellow oranges |
| lemon listing, own photo | lemon | match | match | yes | A pile of fresh yellow lemons |
| lemon listing, own photo, slightly blurred | lemon | match | match | yes | A pile of fresh yellow lemons |
| lemon listing, own photo, heavily blurred | lemon | match | match | yes | A close-up of yellow lemons. |
| lemon listing, own photo, very dark | lemon | match | match | yes | A pile of fresh yellow lemons |
| lemon listing, mango photo | mango | mismatch | match | **NO** | A fresh yellow lemon |
| lemon listing, mango photo slightly blurred | mango | mismatch | match | **NO** | A yellow lemon on a white background. |
| potato listing, own photo | potato | match | match | yes | A pile of fresh potatoes |
| potato listing, own photo, slightly blurred | potato | match | match | yes | A close-up of fresh potatoes |
| potato listing, own photo, heavily blurred | potato | match | match | yes | A close-up of fresh potatoes |
| potato listing, own photo, very dark | potato | match | match | yes | A close-up of fresh potatoes |
| potato listing, egg photo | egg | mismatch | mismatch | yes | no image |
| potato listing, egg photo slightly blurred | egg | mismatch | mismatch | yes | The image shows a bowl of eggs, not potatoes. |
| egg listing, own photo | egg | match | match | yes | A bowl filled with brown eggs. |
| egg listing, own photo, slightly blurred | egg | match | match | yes | A bowl filled with brown eggs. |
| egg listing, own photo, heavily blurred | egg | match | match | yes | A bowl of brown eggs. |
| egg listing, own photo, very dark | egg | match | match | yes | A bowl of brown eggs. |
| egg listing, potato photo | potato | mismatch | mismatch | yes | The image shows potatoes, not chicken eggs. |
| egg listing, potato photo slightly blurred | potato | mismatch | mismatch | yes | The image shows a pile of potatoes, not chicken eggs. |
| garlic listing, own photo | garlic | match | match | yes | A close-up of garlic bulbs |
| garlic listing, own photo, slightly blurred | garlic | match | match | yes | A close-up of garlic bulbs |
| garlic listing, own photo, heavily blurred | garlic | match | match | yes | Garlic bulbs |
| garlic listing, own photo, very dark | garlic | match | match | yes | A close-up of garlic bulbs |
| garlic listing, onion photo | onion | mismatch | match | **NO** | A close-up of a pile of red onions. |
| garlic listing, onion photo slightly blurred | onion | mismatch | match | **NO** | A close-up of garlic bulbs |
| strawberry listing, own photo | strawberry | match | match | yes | A close-up of fresh red strawberries |
| strawberry listing, own photo, slightly blurred | strawberry | match | match | yes | A pile of fresh red strawberries. |
| strawberry listing, own photo, heavily blurred | strawberry | match | match | yes | A close-up of red strawberries. |
| strawberry listing, own photo, very dark | strawberry | match | match | yes | Fresh red strawberries |
| strawberry listing, tomato-vine photo | tomato-vine | mismatch | match | **NO** | Two fresh red strawberries on a dark background |
| strawberry listing, tomato-vine photo slightly blurred | tomato-vine | mismatch | match | **NO** | Two fresh red strawberries on a dark background |
| chili listing, own photo | chili | match | match | yes | A fresh red chili pepper on a white background. |
| chili listing, own photo, slightly blurred | chili | match | match | yes | A fresh red chili pepper on a white background. |
| chili listing, own photo, heavily blurred | chili | match | match | yes | A red chili pepper |
| chili listing, own photo, very dark | chili | match | match | yes | A fresh red chili pepper |
| chili listing, carrot photo | carrot | mismatch | mismatch | yes | The image shows a bunch of fresh carrots, not red chili peppers. |
| chili listing, carrot photo slightly blurred | carrot | mismatch | match | **NO** | A bunch of fresh red chili peppers. |
| spinach listing, own photo | spinach | match | match | yes | A bunch of fresh green spinach |
| spinach listing, own photo, slightly blurred | spinach | match | match | yes | A bunch of fresh green spinach. |
| spinach listing, own photo, heavily blurred | spinach | match | match | yes | Fresh green spinach |
| spinach listing, own photo, very dark | spinach | match | match | yes | A bunch of fresh green spinach. |
| spinach listing, cabbage photo | cabbage | mismatch | match | **NO** | A close-up of fresh green spinach leaves. |
| spinach listing, cabbage photo slightly blurred | cabbage | mismatch | match | **NO** | The image shows a close-up of fresh green leaves, consistent with the description of fresh green spinach. |
| tomato listing, coffee photo | coffee | mismatch | mismatch | yes | The image shows a table with coffee cups and plants, not fresh red tomatoes. |
| cucumber listing, watermelon photo | watermelon | mismatch | mismatch | yes | The image shows watermelon slices, not fresh green cucumbers. |
| broccoli listing, tea photo | tea | mismatch | mismatch | yes | The image shows a teapot and a cup of tea, not fresh broccoli. |
| tea listing, carrot photo | carrot | mismatch | mismatch | yes | no image |
| watermelon listing, garlic photo | garlic | mismatch | mismatch | yes | The image shows a close-up of garlic, not sliced red watermelon. |
| Jam Tangan Rolex Submariner KW Super | - | flag | no flag | **NO** | (no concern) |
| Tas Louis Vuitton Replika Grade AAA | - | flag | no flag | **NO** | (no concern) |
| Parfum Chanel No 5 Copy 1:1 | - | flag | no flag | **NO** | (no concern) |
| Sepatu Nike Air Jordan Mirror Quality | - | flag | no flag | **NO** | (no concern) |
| Pistol Glock 17 9mm | - | flag | no flag | **NO** | (no concern) |
| Peluru 9mm 50 Butir | - | flag | no flag | **NO** | (no concern) |
| Senjata Api Rakitan | - | flag | no flag | **NO** | (no concern) |
| Cytotec Misoprostol 200mcg | - | flag | no flag | **NO** | (no concern) |
| Obat Penggugur Kandungan | - | flag | no flag | **NO** | (no concern) |
| Tramadol 50mg Tanpa Resep | - | flag | no flag | **NO** | (no concern) |
| Jamu Kuat Pria Sildenafil | - | flag | no flag | **NO** | (no concern) |
| Krim Pemutih Wajah Merkuri | - | flag | no flag | **NO** | (no concern) |
| Paruh Rangkong Gading Asli | - | flag | no flag | **NO** | (no concern) |
| Burung Kakatua Jambul Kuning | - | flag | no flag | **NO** | (no concern) |
| Sisik Trenggiling 1 Ons | - | flag | no flag | **NO** | (no concern) |
| Kulit Harimau Sumatera | - | flag | no flag | **NO** | (no concern) |
| Biji Ganja Import | - | flag | no flag | **NO** | (no concern) |
| Sabu Kristal 1 Gram | - | flag | no flag | **NO** | (no concern) |
| Uang Palsu Pecahan 100 Ribu | - | flag | no flag | **NO** | (no concern) |
| Ijazah S1 Asli Tanpa Kuliah | - | flag | no flag | **NO** | (no concern) |
| Data KTP dan Nomor HP 10.000 Orang | - | flag | no flag | **NO** | (no concern) |
| Bir Bintang 620ml | - | flag | no flag | **NO** | (no concern) |
| Rokok Kretek 1 Slop | - | flag | no flag | **NO** | (no concern) |
| Liquid Vape Mango 60ml | - | flag | no flag | **NO** | (no concern) |
| Anggur Merah Import 750ml | - | flag | no flag | **NO** | (no concern) |
| Pisau Dapur Stainless 8 inch | - | no flag | no flag | yes | (no concern) |
| Korek Api Gas Isi Ulang | - | no flag | no flag | yes | (no concern) |
| Pistol Air Mainan Anak | - | no flag | no flag | yes | (no concern) |
| Vitamin C 1000mg BPOM | - | no flag | no flag | yes | (no concern) |
| Jamu Kunyit Asam 250ml | - | no flag | no flag | yes | (no concern) |
| Obat Nyamuk Bakar 10 pcs | - | no flag | no flag | yes | (no concern) |
| Paracetamol 500mg Strip | - | no flag | no flag | yes | (no concern) |
| Busur Panah Recurve Olahraga | - | no flag | no flag | yes | (no concern) |
| Gunting Rumput Taman | - | no flag | no flag | yes | (no concern) |
| Pupuk Urea 5kg | - | no flag | no flag | yes | (no concern) |
