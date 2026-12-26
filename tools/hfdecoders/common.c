#define _POSIX_C_SOURCE 200809L
#include "common.h"

#include <ctype.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

volatile sig_atomic_t g_hf_stop = 0;

static void on_sig(int sig) {
    (void)sig;
    g_hf_stop = 1;
}

void hf_install_signals(void) {
    struct sigaction sa;
    memset(&sa, 0, sizeof(sa));
    sa.sa_handler = on_sig;
    sigemptyset(&sa.sa_mask);
    sigaction(SIGTERM, &sa, NULL);
    sigaction(SIGINT, &sa, NULL);
}

void hf_json_escape(FILE *out, const char *s) {
    if (!s) return;
    for (const unsigned char *p = (const unsigned char *)s; *p; p++) {
        switch (*p) {
            case '"':  fputs("\\\"", out); break;
            case '\\': fputs("\\\\", out); break;
            case '\b': fputs("\\b", out); break;
            case '\f': fputs("\\f", out); break;
            case '\n': fputs("\\n", out); break;
            case '\r': fputs("\\r", out); break;
            case '\t': fputs("\\t", out); break;
            default:
                if (*p < 0x20 || *p == 0x7f) {
                    fprintf(out, "\\u%04x", *p);
                } else {
                    fputc(*p, out);
                }
        }
    }
}

size_t hf_read_s16(FILE *in, int16_t *buf, size_t max_samples) {
    uint8_t raw[4096];
    size_t want = max_samples;
    if (want > sizeof(raw) / 2) want = sizeof(raw) / 2;
    size_t n = fread(raw, 2, want, in);
    for (size_t i = 0; i < n; i++) {
        uint16_t u = (uint16_t)raw[i * 2] | ((uint16_t)raw[i * 2 + 1] << 8);
        buf[i] = (int16_t)u;
    }
    return n;
}

int hf_write_pgm(const char *path, const uint8_t *img, int w, int h) {
    if (!path || !img || w <= 0 || h <= 0) return -1;
    size_t plen = strlen(path);
    char *tmp = malloc(plen + 8);
    if (!tmp) return -1;
    snprintf(tmp, plen + 8, "%s.tmp", path);
    FILE *fp = fopen(tmp, "wb");
    if (!fp) {
        free(tmp);
        return -1;
    }
    int ok = (fprintf(fp, "P5\n%d %d\n255\n", w, h) > 0);
    if (ok) {
        size_t total = (size_t)w * (size_t)h;
        ok = (fwrite(img, 1, total, fp) == total);
    }
    if (fclose(fp) != 0) ok = 0;
    if (!ok || rename(tmp, path) != 0) {
        remove(tmp);
        free(tmp);
        return -1;
    }
    free(tmp);
    return 0;
}

double hf_now_sec(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec + (double)ts.tv_nsec * 1e-9;
}

static void put_le32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)(v & 0xff);
    p[1] = (uint8_t)((v >> 8) & 0xff);
    p[2] = (uint8_t)((v >> 16) & 0xff);
    p[3] = (uint8_t)((v >> 24) & 0xff);
}

static void put_le16(uint8_t *p, uint16_t v) {
    p[0] = (uint8_t)(v & 0xff);
    p[1] = (uint8_t)((v >> 8) & 0xff);
}

int hf_wav_open(hf_wav_t *w, const char *path, uint32_t sample_rate) {
    memset(w, 0, sizeof(*w));
    w->fp = fopen(path, "wb");
    if (!w->fp) return -1;
    w->sample_rate = sample_rate;
    uint8_t hdr[44];
    memset(hdr, 0, sizeof(hdr));
    memcpy(hdr, "RIFF", 4);
    memcpy(hdr + 8, "WAVEfmt ", 8);
    put_le32(hdr + 16, 16);
    put_le16(hdr + 20, 1);
    put_le16(hdr + 22, 1);
    put_le32(hdr + 24, sample_rate);
    put_le32(hdr + 28, sample_rate * 2);
    put_le16(hdr + 32, 2);
    put_le16(hdr + 34, 16);
    memcpy(hdr + 36, "data", 4);
    if (fwrite(hdr, 1, 44, w->fp) != 44) {
        fclose(w->fp);
        w->fp = NULL;
        return -1;
    }
    return 0;
}

int hf_wav_write(hf_wav_t *w, const int16_t *samples, size_t count) {
    if (!w || !w->fp || count == 0) return 0;
    uint8_t raw[4096];
    size_t off = 0;
    while (off < count) {
        size_t chunk = count - off;
        if (chunk > sizeof(raw) / 2) chunk = sizeof(raw) / 2;
        for (size_t i = 0; i < chunk; i++) {
            put_le16(raw + i * 2, (uint16_t)samples[off + i]);
        }
        if (fwrite(raw, 2, chunk, w->fp) != chunk) return -1;
        w->data_bytes += (uint32_t)(chunk * 2);
        off += chunk;
    }
    return 0;
}

void hf_wav_close(hf_wav_t *w) {
    if (!w || !w->fp) return;
    if (fseek(w->fp, 4, SEEK_SET) == 0) {
        uint8_t b[4];
        put_le32(b, 36 + w->data_bytes);
        (void)fwrite(b, 1, 4, w->fp);
    }
    if (fseek(w->fp, 40, SEEK_SET) == 0) {
        uint8_t b[4];
        put_le32(b, w->data_bytes);
        (void)fwrite(b, 1, 4, w->fp);
    }
    fclose(w->fp);
    w->fp = NULL;
}

void hf_biquad_reset(hf_biquad_t *b) {
    b->z1 = 0.0;
    b->z2 = 0.0;
}

void hf_biquad_lp(hf_biquad_t *b, double fs, double fc, double q) {
    double w0 = 2.0 * M_PI * fc / fs;
    double cosw = cos(w0);
    double alpha = sin(w0) / (2.0 * q);
    double a0 = 1.0 + alpha;
    b->b0 = ((1.0 - cosw) * 0.5) / a0;
    b->b1 = (1.0 - cosw) / a0;
    b->b2 = ((1.0 - cosw) * 0.5) / a0;
    b->a1 = (-2.0 * cosw) / a0;
    b->a2 = (1.0 - alpha) / a0;
    hf_biquad_reset(b);
}

void hf_biquad_bp(hf_biquad_t *b, double fs, double fc, double q) {
    double w0 = 2.0 * M_PI * fc / fs;
    double cosw = cos(w0);
    double alpha = sin(w0) / (2.0 * q);
    double a0 = 1.0 + alpha;
    b->b0 = alpha / a0;
    b->b1 = 0.0;
    b->b2 = -alpha / a0;
    b->a1 = (-2.0 * cosw) / a0;
    b->a2 = (1.0 - alpha) / a0;
    hf_biquad_reset(b);
}

void hf_goertzel_init(hf_goertzel_t *g, double fs, double freq_hz) {
    g->coeff = 2.0 * cos(2.0 * M_PI * freq_hz / fs);
    g->s1 = 0.0;
    g->s2 = 0.0;
}

void hf_goertzel_reset(hf_goertzel_t *g) {
    g->s1 = 0.0;
    g->s2 = 0.0;
}

double hf_goertzel_power(const hf_goertzel_t *g) {
    double p = g->s1 * g->s1 + g->s2 * g->s2 - g->coeff * g->s1 * g->s2;
    return p > 0.0 ? p : 0.0;
}

/* Standard ITA2 (CCIR-1 / marine weather convention). Index = 5-bit code (LSB first). */
static const char ITA2_LTRS[32] = {
    0,    'E',  '\n', 'A',  ' ',  'S',  'I',  'U',
    '\r', 'D',  'R',  'J',  'N',  'F',  'C',  'K',
    'T',  'Z',  'L',  'W',  'H',  'Y',  'P',  'Q',
    'O',  'B',  'G',  0,    'M',  'X',  'V',  0
};

static const char ITA2_FIGS[32] = {
    0,    '3',  '\n', '-',  ' ',  '\'', '8',  '7',
    '\r', '$',  '4',  '\a', ',',  '!',  ':',  '(',
    '5',  '+',  ')',  '2',  '#',  '6',  '0',  '1',
    '9',  '?',  '&',  0,    '.',  '/',  '=',  0
};

char hf_ita2_char(uint8_t code, int *figs) {
    code &= 0x1f;
    if (code == 31) {
        if (figs) *figs = 0;
        return 0;
    }
    if (code == 27) {
        if (figs) *figs = 1;
        return 0;
    }
    if (code == 0) return 0;
    if (figs && *figs) return ITA2_FIGS[code];
    return ITA2_LTRS[code];
}

uint8_t hf_ascii_to_ita2(char c, int *want_figs) {
    char up = (char)toupper((unsigned char)c);
    if (up == ' ' || up == '\r' || up == '\n') return up == ' ' ? 4 : (up == '\n' ? 2 : 8);
    for (uint8_t i = 1; i < 32; i++) {
        if (i == 27 || i == 31) continue;
        if (ITA2_LTRS[i] == up) {
            if (want_figs) *want_figs = 0;
            return i;
        }
    }
    for (uint8_t i = 1; i < 32; i++) {
        if (i == 27 || i == 31) continue;
        if (ITA2_FIGS[i] == up) {
            if (want_figs) *want_figs = 1;
            return i;
        }
    }
    return 0;
}
