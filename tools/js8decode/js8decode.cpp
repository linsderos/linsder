// js8decode: tiny headless JS8 decoder for Linsder.
//
//   js8decode <file.wav> [submode-mask]   decode one 15 s slot (12 kHz, mono, s16le)
//   js8decode --selftest                  encode a message, decode it, print the result
//
// Output, one line per decoded frame:   <snr> <dt> <hz> <text>
//
// Built on gfsk8-modem-clean (GPL-3.0), so this tool is GPL-3.0 as well.

#include "gfsk8modem.h"
#include "../src/constants.h"
#include "../src/DecodedText.h"

#include <algorithm>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>

static bool read_wav(const char *path, std::vector<int16_t> &out, int &rate) {
    FILE *f = fopen(path, "rb");
    if (!f) {
        fprintf(stderr, "js8decode: cannot open %s\n", path);
        return false;
    }
    auto r16 = [&]() -> uint16_t {
        uint8_t b[2] = {0, 0};
        if (fread(b, 1, 2, f) != 2) return 0;
        return (uint16_t)(b[0] | b[1] << 8);
    };
    auto r32 = [&]() -> uint32_t {
        uint8_t b[4] = {0, 0, 0, 0};
        if (fread(b, 1, 4, f) != 4) return 0;
        return (uint32_t)(b[0] | b[1] << 8 | b[2] << 16 | (uint32_t)b[3] << 24);
    };
    char tag[4];
    if (fread(tag, 1, 4, f) != 4 || memcmp(tag, "RIFF", 4) != 0) {
        fprintf(stderr, "js8decode: not a RIFF file\n");
        fclose(f);
        return false;
    }
    r32();
    if (fread(tag, 1, 4, f) != 4 || memcmp(tag, "WAVE", 4) != 0) {
        fprintf(stderr, "js8decode: not a WAVE file\n");
        fclose(f);
        return false;
    }
    bool have_fmt = false, have_data = false;
    uint32_t data_bytes = 0;
    while (fread(tag, 1, 4, f) == 4) {
        uint32_t sz = r32();
        if (memcmp(tag, "fmt ", 4) == 0) {
            uint16_t fmt = r16();
            uint16_t ch = r16();
            rate = (int)r32();
            r32();
            r16();
            uint16_t bits = r16();
            if (sz > 16) fseek(f, (long)(sz - 16), SEEK_CUR);
            if (fmt != 1 || ch != 1 || bits != 16) {
                fprintf(stderr, "js8decode: need PCM mono 16-bit\n");
                fclose(f);
                return false;
            }
            have_fmt = true;
        } else if (memcmp(tag, "data", 4) == 0) {
            data_bytes = sz;
            have_data = true;
            break;
        } else {
            fseek(f, (long)sz, SEEK_CUR);
        }
    }
    if (!have_fmt || !have_data) {
        fprintf(stderr, "js8decode: missing fmt/data chunk\n");
        fclose(f);
        return false;
    }
    size_t n = data_bytes / 2;
    out.resize(n);
    size_t got = fread(out.data(), 2, n, f);
    out.resize(got);
    fclose(f);
    return true;
}

// Replace anything that would break the one-line-per-frame format.
static std::string clean(const std::string &s) {
    std::string o;
    o.reserve(s.size());
    for (unsigned char c : s) o.push_back((c < 32 || c == 127) ? ' ' : (char)c);
    return o;
}

static int decode_samples(const std::vector<int16_t> &wav, int mask) {
    std::vector<int16_t> snap(GFSK8_RX_SAMPLE_SIZE, 0);
    size_t n = std::min(wav.size(), (size_t)GFSK8_RX_SAMPLE_SIZE);
    // Audio sits at the END of the ring-buffer snapshot, like the library's own sample app.
    std::copy(wav.end() - (long)n, wav.end(), snap.begin() + (long)(GFSK8_RX_SAMPLE_SIZE - n));

    gfsk8::Decoder dec(mask);
    int count = 0;
    dec.decode(std::span<const int16_t>(snap.data(), snap.size()), 0,
               [&](const gfsk8::Decoded &d) {
                   DecodedText dt(d.message, d.frameType, d.submode);
                   printf("%d %.2f %.0f %s\n", d.snrDb, d.dtSeconds, d.frequencyHz,
                          clean(dt.message()).c_str());
                   fflush(stdout);
                   ++count;
               });
    return count;
}

static int selftest() {
    auto frames = gfsk8::pack("TA1ABC", "KN41", "CQ CQ CQ");
    if (frames.empty()) {
        fprintf(stderr, "selftest: pack failed\n");
        return 2;
    }
    std::vector<int16_t> wav(15 * 12000, 0);
    auto pcm = gfsk8::modulate(gfsk8::Submode::Normal, frames[0].frameType, frames[0].payload, 1500.0);
    if (pcm.empty()) {
        fprintf(stderr, "selftest: modulate failed\n");
        return 2;
    }
    for (size_t i = 0; i < pcm.size() && i < wav.size(); ++i) {
        float s = std::clamp(pcm[i], -1.0f, 1.0f);
        wav[i] = (int16_t)(s * 16000.0f);
    }
    return decode_samples(wav, 1 << 0) > 0 ? 0 : 1;
}

int main(int argc, char **argv) {
    if (argc >= 2 && strcmp(argv[1], "--selftest") == 0) return selftest();
    if (argc < 2) {
        fprintf(stderr, "usage: %s <file.wav> [submode-mask]\n", argv[0]);
        return 2;
    }
    int mask = argc >= 3 ? atoi(argv[2]) : 1;  // Normal only: cheapest on a slow processor
    std::vector<int16_t> wav;
    int rate = 0;
    if (!read_wav(argv[1], wav, rate)) return 2;
    if (rate != GFSK8_RX_SAMPLE_RATE) {
        fprintf(stderr, "js8decode: expected %d Hz, got %d\n", GFSK8_RX_SAMPLE_RATE, rate);
        return 2;
    }
    if (wav.empty()) return 1;
    return decode_samples(wav, mask) > 0 ? 0 : 1;
}
