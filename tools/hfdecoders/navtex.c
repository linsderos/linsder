#define _POSIX_C_SOURCE 200809L
#include "common.h"

#include <ctype.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CCIR_ALPHA 0x0F
#define CCIR_BETA  0x33
#define CCIR_RQ    0x66
#define CCIR_FIGS  0x36
#define CCIR_LTRS  0x5A
#define CCIR_NULL  0x6A

typedef struct {
    uint8_t code;
    uint8_t ita2; /* 5-bit ITA2 index */
} ccir_map_t;

/* Exact ITU-R M.476-5 / CCIR-476 7-bit constant-ratio table (4 marks / 3 spaces, LSB sent first). */
static const ccir_map_t CCIR_TABLE[32] = {
    {0x47, 3},   /* A / - */
    {0x72, 25},  /* B / ? */
    {0x1D, 14},  /* C / : */
    {0x53, 9},   /* D / $ */
    {0x56, 1},   /* E / 3 */
    {0x1B, 13},  /* F / ! */
    {0x35, 26},  /* G / & */
    {0x69, 20},  /* H / # */
    {0x4D, 6},   /* I / 8 */
    {0x17, 11},  /* J / BEL */
    {0x1E, 15},  /* K / ( */
    {0x65, 18},  /* L / ) */
    {0x39, 28},  /* M / . */
    {0x59, 12},  /* N / , */
    {0x71, 24},  /* O / 9 */
    {0x2D, 22},  /* P / 0 */
    {0x2E, 23},  /* Q / 1 */
    {0x55, 10},  /* R / 4 */
    {0x4B, 5},   /* S / ' */
    {0x74, 16},  /* T / 5 */
    {0x4E, 7},   /* U / 7 */
    {0x3C, 30},  /* V / = */
    {0x27, 19},  /* W / 2 */
    {0x3A, 29},  /* X / / */
    {0x2B, 21},  /* Y / 6 */
    {0x63, 17},  /* Z / + */
    {0x78, 8},   /* CR */
    {0x6C, 2},   /* LF */
    {0x5C, 4},   /* SP */
    {0x5A, 31},  /* LTRS */
    {0x36, 27},  /* FIGS */
    {0x6A, 0},   /* NULL / char 32 */
};

static int popcount7(uint8_t x) {
    int c = 0;
    for (int i = 0; i < 7; i++) c += (x >> i) & 1;
    return c;
}

int navtex_ccir_valid(uint8_t code) {
    return popcount7((uint8_t)(code & 0x7f)) == 4;
}

uint8_t navtex_ita2_to_ccir(uint8_t ita2) {
    ita2 &= 0x1f;
    for (size_t i = 0; i < 32; i++) {
        if (CCIR_TABLE[i].ita2 == ita2) return CCIR_TABLE[i].code;
    }
    return CCIR_NULL;
}

static char ccir_to_char(uint8_t code, int *figs) {
    code &= 0x7f;
    if (code == CCIR_ALPHA || code == CCIR_BETA || code == CCIR_RQ || code == CCIR_NULL) return 0;
    if (code == CCIR_LTRS) { *figs = 0; return 0; }
    if (code == CCIR_FIGS) { *figs = 1; return 0; }
    for (size_t i = 0; i < 32; i++) {
        if (CCIR_TABLE[i].code == code) {
            return hf_ita2_char(CCIR_TABLE[i].ita2, figs);
        }
    }
    return 0;
}

typedef void (*navtex_msg_cb_t)(const char *header, const char *body, void *user);

typedef struct {
    int rate;
    double center_hz;
    double shift_hz;
    int reverse;
    int emit_json;
    navtex_msg_cb_t cb;
    void *user;
} navtex_opts_t;

typedef struct {
    int synced;
    int slot_parity; /* 0 = expect DX, 1 = expect RX */
    uint8_t shift_reg;
    uint8_t dx_hist[8];
    int hist_pos;
    int figs;
    int in_msg;
    char msg[16384];
    size_t msg_len;
    char header[8];
    double last_partial_sec;
    int bad_streak;
} navtex_state_t;

static void emit_bulletin(navtex_state_t *st, const navtex_opts_t *opts) {
    if (st->msg_len == 0) return;
    st->msg[st->msg_len] = '\0';
    /* Trim trailing NNNN if present */
    char *end = strstr(st->msg, "NNNN");
    if (end) *end = '\0';
    char *start = st->msg;
    while (*start == '\r' || *start == '\n' || *start == ' ') start++;
    size_t n = strlen(start);
    while (n > 0 && (start[n - 1] == '\r' || start[n - 1] == '\n' || start[n - 1] == ' ')) {
        start[--n] = '\0';
    }
    if (n > 0) {
        if (opts->cb) opts->cb(st->header, start, opts->user);
        if (opts->emit_json) {
            fputs("{\"event\":\"bulletin\",\"mode\":\"navtex\",\"header\":\"", stdout);
            hf_json_escape(stdout, st->header);
            fputs("\",\"text\":\"", stdout);
            hf_json_escape(stdout, start);
            fputs("\"}\n", stdout);
            fflush(stdout);
        }
    }
    st->msg_len = 0;
    st->msg[0] = '\0';
    st->header[0] = '\0';
    st->in_msg = 0;
}

static void push_decoded_char(navtex_state_t *st, char ch, const navtex_opts_t *opts) {
    if (!ch || ch == '\a') return;
    if (ch == '\r') return;
    if (st->msg_len + 2 >= sizeof(st->msg)) {
        emit_bulletin(st, opts);
    }
    st->msg[st->msg_len++] = ch;
    st->msg[st->msg_len] = '\0';

    /* Detect ZCZC <B1B2B3B4> header anywhere near the start of buffer. */
    if (!st->in_msg) {
        if (st->msg_len > 200) {
            /* Keep tail so we don't miss ZCZC straddling boundary */
            memmove(st->msg, st->msg + st->msg_len - 32, 32);
            st->msg_len = 32;
            st->msg[st->msg_len] = '\0';
        }
        char *z = strstr(st->msg, "ZCZC");
        if (z && strlen(z) >= 9) {
            /* Format: ZCZC IA42 */
            char *h = z + 4;
            while (*h == ' ') h++;
            if (strlen(h) >= 4) {
                memcpy(st->header, h, 4);
                st->header[4] = '\0';
                st->in_msg = 1;
                /* Shift buffer so bulletin starts cleanly after header */
                size_t keep = strlen(h + 4);
                memmove(st->msg, h + 4, keep);
                st->msg_len = keep;
                st->msg[st->msg_len] = '\0';
                /* Trim leading newline/space */
                while (st->msg_len > 0 && (st->msg[0] == '\n' || st->msg[0] == ' ')) {
                    memmove(st->msg, st->msg + 1, st->msg_len);
                    st->msg_len--;
                }
            }
        }
    } else {
        if (strstr(st->msg, "NNNN") != NULL) {
            emit_bulletin(st, opts);
        } else if (opts->emit_json) {
            double now = hf_now_sec();
            if (now - st->last_partial_sec >= 1.5 && st->msg_len > 0) {
                st->last_partial_sec = now;
                fputs("{\"event\":\"partial\",\"mode\":\"navtex\",\"header\":\"", stdout);
                hf_json_escape(stdout, st->header);
                fputs("\",\"text\":\"", stdout);
                size_t show = st->msg_len > 160 ? st->msg_len - 160 : 0;
                hf_json_escape(stdout, st->msg + show);
                fputs("\"}\n", stdout);
                fflush(stdout);
            }
        }
    }
}

static void on_symbol(navtex_state_t *st, uint8_t sym, const navtex_opts_t *opts) {
    sym &= 0x7f;
    int sym_ok = navtex_ccir_valid(sym);
    if (!sym_ok) {
        st->bad_streak++;
        if (st->bad_streak > 24) {
            st->synced = 0;
            st->bad_streak = 0;
            return;
        }
    } else {
        st->bad_streak = 0;
    }

    if (st->slot_parity == 0) {
        /* Always advance DX/RX parity even on an invalid symbol so FEC stays aligned. */
        st->dx_hist[st->hist_pos & 7] = sym_ok ? sym : 0;
        st->slot_parity = 1;
        return;
    }

    /* RX slot pairs with DX emitted 2 DX slots earlier (DX(k), RX(k-2)). */
    uint8_t dx = st->dx_hist[(st->hist_pos - 2) & 7];
    st->hist_pos = (st->hist_pos + 1) & 7;
    st->slot_parity = 0;

    uint8_t chosen = 0;
    int dx_ok = (dx != 0) && navtex_ccir_valid(dx);
    int rx_ok = sym_ok;
    if (dx == CCIR_ALPHA && sym == CCIR_BETA) return;
    if (dx_ok && rx_ok && dx == sym) chosen = dx;
    else if (dx_ok && !rx_ok) chosen = dx;
    else if (!dx_ok && rx_ok) chosen = sym;
    else if (dx_ok && dx != CCIR_ALPHA && dx != CCIR_BETA && dx != CCIR_RQ) {
        chosen = (sym == CCIR_ALPHA || sym == CCIR_BETA || sym == CCIR_RQ) ? dx : 0;
    }

    if (chosen == 0) {
        if (st->in_msg) push_decoded_char(st, '_', opts);
        return;
    }
    char ch = ccir_to_char(chosen, &st->figs);
    if (ch) push_decoded_char(st, ch, opts);
}

static void on_bit(navtex_state_t *st, int bit, int *bit_in_sym, const navtex_opts_t *opts) {
    /* Shift LSB-first 7-bit symbol into shift_reg (newest bit enters bit 6). */
    st->shift_reg = (uint8_t)((st->shift_reg >> 1) | ((bit & 1) << 6));

    if (!st->synced) {
        if (st->shift_reg == CCIR_ALPHA || st->shift_reg == CCIR_BETA) {
            st->synced = 1;
            *bit_in_sym = 0;
            st->slot_parity = (st->shift_reg == CCIR_ALPHA) ? 1 : 0;
            memset(st->dx_hist, 0, sizeof(st->dx_hist));
            st->hist_pos = 0;
            st->figs = 0;
            st->bad_streak = 0;
        }
        return;
    }

    (*bit_in_sym)++;
    if (*bit_in_sym >= 7) {
        *bit_in_sym = 0;
        on_symbol(st, st->shift_reg, opts);
    }
}

int navtex_decode_stream(FILE *in, const navtex_opts_t *opts) {
    int rate = opts->rate > 0 ? opts->rate : 12000;
    double center = opts->center_hz > 0 ? opts->center_hz : 1000.0;
    double half_shift = (opts->shift_hz > 0 ? opts->shift_hz : 170.0) * 0.5;
    double f_mark = opts->reverse ? (center - half_shift) : (center + half_shift);
    double f_space = opts->reverse ? (center + half_shift) : (center - half_shift);
    double spb = (double)rate / 100.0; /* 100 baud */

    hf_biquad_t lpm_i, lpm_q, lps_i, lps_q;
    hf_biquad_lp(&lpm_i, (double)rate, 95.0, 0.7071);
    hf_biquad_lp(&lpm_q, (double)rate, 95.0, 0.7071);
    hf_biquad_lp(&lps_i, (double)rate, 95.0, 0.7071);
    hf_biquad_lp(&lps_q, (double)rate, 95.0, 0.7071);

    double pm = 0.0, ps = 0.0;
    double dm = 2.0 * M_PI * f_mark / (double)rate;
    double ds = 2.0 * M_PI * f_space / (double)rate;
    double bit_pos = 0.0;
    int prev_sign = 0;
    int bit_in_sym = 0;

    navtex_state_t st;
    memset(&st, 0, sizeof(st));
    st.last_partial_sec = hf_now_sec();

    if (opts->emit_json) {
        fprintf(stdout, "{\"event\":\"status\",\"mode\":\"navtex\",\"state\":\"listening\",\"center_hz\":%.1f,\"shift_hz\":%.1f}\n",
                center, half_shift * 2.0);
        fflush(stdout);
    }

    int16_t pcm[2048];
    while (!g_hf_stop) {
        size_t n = hf_read_s16(in, pcm, 2048);
        if (n == 0) break;

        for (size_t k = 0; k < n; k++) {
            double x = (double)pcm[k] / 32768.0;
            double mi = hf_biquad_step(&lpm_i, x * cos(pm));
            double mq = hf_biquad_step(&lpm_q, -x * sin(pm));
            double si = hf_biquad_step(&lps_i, x * cos(ps));
            double sq = hf_biquad_step(&lps_q, -x * sin(ps));
            pm += dm; if (pm >= 2.0 * M_PI) pm -= 2.0 * M_PI;
            ps += ds; if (ps >= 2.0 * M_PI) ps -= 2.0 * M_PI;

            double diff = hypot(mi, mq) - hypot(si, sq);
            int cur_sign = diff >= 0.0 ? 1 : 0;

            /* Transition-directed clock lock nudges sampling point toward mid-bit. */
            if (cur_sign != prev_sign) {
                prev_sign = cur_sign;
                double err = bit_pos - 0.5 * spb;
                if (fabs(err) < 0.4 * spb) {
                    bit_pos -= err * 0.25;
                } else {
                    bit_pos = 0.0;
                }
            }

            bit_pos += 1.0;
            if (bit_pos >= spb) {
                bit_pos -= spb;
                on_bit(&st, cur_sign, &bit_in_sym, opts);
            }
        }
    }

    if (st.in_msg && st.msg_len > 8) emit_bulletin(&st, opts);
    return 0;
}

#ifndef HF_NO_MAIN
int main(int argc, char **argv) {
    hf_install_signals();
    navtex_opts_t opts;
    memset(&opts, 0, sizeof(opts));
    opts.rate = 12000;
    opts.center_hz = 1000.0;
    opts.shift_hz = 170.0;
    opts.emit_json = 1;

    const char *in_path = "-";
    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--in") == 0 && i + 1 < argc) in_path = argv[++i];
        else if (strcmp(argv[i], "--rate") == 0 && i + 1 < argc) opts.rate = atoi(argv[++i]);
        else if (strcmp(argv[i], "--center") == 0 && i + 1 < argc) opts.center_hz = atof(argv[++i]);
        else if (strcmp(argv[i], "--shift") == 0 && i + 1 < argc) opts.shift_hz = atof(argv[++i]);
        else if (strcmp(argv[i], "--reverse") == 0 && i + 1 < argc) opts.reverse = atoi(argv[++i]);
    }
    FILE *in = stdin;
    if (strcmp(in_path, "-") != 0) {
        in = fopen(in_path, "rb");
        if (!in) return 1;
    }
    int rc = navtex_decode_stream(in, &opts);
    if (in != stdin) fclose(in);
    return rc == 0 ? 0 : 1;
}
#endif
