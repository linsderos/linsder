#define _POSIX_C_SOURCE 200809L
#include "common.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef void (*rtty_msg_cb_t)(const char *text, void *user);

typedef struct {
    int rate;
    double center_hz;
    double shift_hz;
    double baud;
    int reverse;
    int uos;
    int idle_sec;
    int emit_json;
    rtty_msg_cb_t cb;
    void *user;
} rtty_opts_t;

typedef struct {
    char buf[16384];
    size_t len;
    int figs;
    int last_char_sample;
    int64_t sample_idx;
    int64_t last_activity;
    double last_partial_sec;
} rtty_state_t;

static void rtty_flush(rtty_state_t *st, const rtty_opts_t *opts) {
    while (st->len > 0 && (st->buf[st->len - 1] == '\r' || st->buf[st->len - 1] == '\n' || st->buf[st->len - 1] == ' ')) {
        st->len--;
    }
    if (st->len == 0) return;
    st->buf[st->len] = '\0';
    if (opts->cb) opts->cb(st->buf, opts->user);
    if (opts->emit_json) {
        fputs("{\"event\":\"bulletin\",\"mode\":\"rtty\",\"text\":\"", stdout);
        hf_json_escape(stdout, st->buf);
        fputs("\"}\n", stdout);
        fflush(stdout);
    }
    st->len = 0;
    st->buf[0] = '\0';
}

static void rtty_push_char(rtty_state_t *st, char ch, const rtty_opts_t *opts) {
    if (!ch || ch == '\a' || ch == '\r') return;
    if (st->len + 2 >= sizeof(st->buf)) rtty_flush(st, opts);
    if (st->len == 0 && (ch == '\n' || ch == ' ')) return;
    st->buf[st->len++] = ch;
    st->buf[st->len] = '\0';
    st->last_activity = st->sample_idx;

    if (strstr(st->buf, "NNNN") != NULL) {
        char *p = strstr(st->buf, "NNNN");
        *p = '\0';
        st->len = strlen(st->buf);
        rtty_flush(st, opts);
        return;
    }
    if (opts->emit_json) {
        double now = hf_now_sec();
        if (now - st->last_partial_sec >= 1.5 && st->len > 0) {
            st->last_partial_sec = now;
            size_t show = st->len > 160 ? st->len - 160 : 0;
            fputs("{\"event\":\"partial\",\"mode\":\"rtty\",\"text\":\"", stdout);
            hf_json_escape(stdout, st->buf + show);
            fputs("\"}\n", stdout);
            fflush(stdout);
        }
    }
}

int rtty_decode_stream(FILE *in, const rtty_opts_t *opts) {
    int rate = opts->rate > 0 ? opts->rate : 12000;
    double center = opts->center_hz > 0 ? opts->center_hz : 1500.0;
    double half_shift = (opts->shift_hz > 0 ? opts->shift_hz : 450.0) * 0.5;
    double baud = opts->baud > 1.0 ? opts->baud : 50.0;
    double f_mark = opts->reverse ? (center - half_shift) : (center + half_shift);
    double f_space = opts->reverse ? (center + half_shift) : (center - half_shift);
    double spb = (double)rate / baud;
    double lp_fc = baud * 0.95;
    if (lp_fc > half_shift * 0.9) lp_fc = half_shift * 0.9;
    if (lp_fc < 35.0) lp_fc = 35.0;

    hf_biquad_t lpm_i, lpm_q, lps_i, lps_q;
    hf_biquad_lp(&lpm_i, (double)rate, lp_fc, 0.7071);
    hf_biquad_lp(&lpm_q, (double)rate, lp_fc, 0.7071);
    hf_biquad_lp(&lps_i, (double)rate, lp_fc, 0.7071);
    hf_biquad_lp(&lps_q, (double)rate, lp_fc, 0.7071);

    double pm = 0.0, ps = 0.0;
    double dm = 2.0 * M_PI * f_mark / (double)rate;
    double ds = 2.0 * M_PI * f_space / (double)rate;

    /* Async UART state: 0=idle (wait mark->space), 1=start confirm, 2=data bits, 3=stop confirm */
    int state = 0;
    int prev_bit = 1;
    double timer = 0.0;
    int data_bit = 0;
    uint8_t byte_val = 0;

    rtty_state_t st;
    memset(&st, 0, sizeof(st));
    st.last_partial_sec = hf_now_sec();
    int64_t idle_samples = (int64_t)rate * (int64_t)(opts->idle_sec > 0 ? opts->idle_sec : 15);

    if (opts->emit_json) {
        fprintf(stdout, "{\"event\":\"status\",\"mode\":\"rtty\",\"state\":\"listening\",\"center_hz\":%.1f,\"baud\":%.2f,\"shift_hz\":%.1f}\n",
                center, baud, half_shift * 2.0);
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

            int bit = (hypot(mi, mq) >= hypot(si, sq)) ? 1 : 0; /* 1=mark, 0=space */
            st.sample_idx++;

            if (state == 0) {
                if (prev_bit == 1 && bit == 0) {
                    state = 1;
                    timer = 0.5 * spb;
                }
            } else {
                timer -= 1.0;
                if (timer <= 0.0) {
                    if (state == 1) {
                        if (bit == 0) {
                            state = 2;
                            data_bit = 0;
                            byte_val = 0;
                            timer += spb;
                        } else {
                            state = 0;
                        }
                    } else if (state == 2) {
                        byte_val |= (uint8_t)(bit << data_bit);
                        data_bit++;
                        if (data_bit >= 5) {
                            state = 3;
                            timer += spb;
                        } else {
                            timer += spb;
                        }
                    } else if (state == 3) {
                        if (bit == 1) {
                            if (opts->uos && byte_val == 4) st.figs = 0;
                            char ch = hf_ita2_char(byte_val, &st.figs);
                            if (ch) rtty_push_char(&st, ch, opts);
                        }
                        state = 0;
                    }
                }
            }
            prev_bit = bit;

            if (st.len > 0 && st.sample_idx - st.last_activity > idle_samples) {
                rtty_flush(&st, opts);
            }
        }
    }
    rtty_flush(&st, opts);
    return 0;
}

#ifndef HF_NO_MAIN
int main(int argc, char **argv) {
    hf_install_signals();
    rtty_opts_t opts;
    memset(&opts, 0, sizeof(opts));
    opts.rate = 12000;
    opts.center_hz = 1500.0;
    opts.shift_hz = 450.0;
    opts.baud = 50.0;
    opts.uos = 1;
    opts.idle_sec = 15;
    opts.emit_json = 1;

    const char *in_path = "-";
    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--in") == 0 && i + 1 < argc) in_path = argv[++i];
        else if (strcmp(argv[i], "--rate") == 0 && i + 1 < argc) opts.rate = atoi(argv[++i]);
        else if (strcmp(argv[i], "--center") == 0 && i + 1 < argc) opts.center_hz = atof(argv[++i]);
        else if (strcmp(argv[i], "--shift") == 0 && i + 1 < argc) opts.shift_hz = atof(argv[++i]);
        else if (strcmp(argv[i], "--baud") == 0 && i + 1 < argc) opts.baud = atof(argv[++i]);
        else if (strcmp(argv[i], "--reverse") == 0 && i + 1 < argc) opts.reverse = atoi(argv[++i]);
        else if (strcmp(argv[i], "--uos") == 0 && i + 1 < argc) opts.uos = atoi(argv[++i]);
        else if (strcmp(argv[i], "--idle-sec") == 0 && i + 1 < argc) opts.idle_sec = atoi(argv[++i]);
    }
    FILE *in = stdin;
    if (strcmp(in_path, "-") != 0) {
        in = fopen(in_path, "rb");
        if (!in) return 1;
    }
    int rc = rtty_decode_stream(in, &opts);
    if (in != stdin) fclose(in);
    return rc == 0 ? 0 : 1;
}
#endif
