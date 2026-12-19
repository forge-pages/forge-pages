# Passphrase word list

`eff_large_wordlist.txt` is the Electronic Frontier Foundation's large word list for passphrases
without its dice numbers and without its four hyphenated entries (`drop-down`, `felt-tip`,
`t-shirt`, `yo-yo`), because generated passphrases join words with hyphens. That leaves 7,772 words
of 3–9 lowercase letters. Generated passwords are three words from it, each sampled independently and
uniformly with `crypto/rand`: log2(7772³) ≈ 38.8 bits.

- Source: <https://www.eff.org/files/2016/07/18/eff_large_wordlist.txt>, published with
  <https://www.eff.org/deeplinks/2016/07/new-wordlists-random-passphrases> (July 2016)
- SHA-256 of the original file: `addd35536511597a02fa0a9ff1e5284677b8883b83e986e43f15a3db996b903e`
- Licence: Creative Commons Attribution 3.0 United States (CC BY 3.0 US),
  <https://creativecommons.org/licenses/by/3.0/us/>. © Electronic Frontier Foundation.
- Modifications: the dice-number column was dropped and the hyphenated words removed.
