#define _POSIX_C_SOURCE 200809L
#include "common.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef void (*cw_msg_cb_t)(const char *text, double wpm, void *user);

typedef struct {
    int rate;
    double center_hz; /* 0 = auto-track strongest tone in 450..1100 Hz */
    double wpm_hint;  /* 0 = adaptive */
    int idle_sec;
    int emit_json;
    cw_msg_cb_t cb;
    void *user;
} cw_opts_t;

typedef struct {
    const char *morse;
    char ch;
} morse_entry_t;

static const morse_entry_t MORSE_TABLE[] = {
    {".-", 'A'}, {"-...", 'B'}, {"-.-.", 'C'}, {"-..", 'D'}, {".", 'E'},
    {"..-.", 'F'}, {"--.", 'G'}, {"....", 'H'}, {"..", 'I'}, {".---", 'J'},
    {"-.-", 'K'}, {".-..", 'L'}, {"--", 'M'}, {"-.", 'N'}, {"---", 'O'},
    {".--.", 'P'}, {"--.-", 'Q'}, {".-.", 'R'}, {"...", 'S'}, {"-", 'T'},
    {"..-", 'U'}, {"...-", 'V'}, {".--", 'W'}, {"-..-", 'X'}, {"-.--", 'Y'},
    {"--..", 'Z'},
    {"-----", '0'}, {".----", '1'}, {"..---", '2'}, {"...--", '3'}, {"....-", '4'},
    {".....", '5'}, {"-....", '6'}, {"--...", '7'}, {"---..", '8'}, {"----.", '9'},
    {".-.-.-", '.'}, {"--..--", ','}, {"..--..", '?'}, {"-..-.", '/'},
    {"-...-", '='}, {".-.-.", '+'}, {"-....-", '-'}, {"-.--.", '('}, {"-.--.-", ')'},
    {NULL, 0}
};

static char morse_lookup(const char *sym) {
    for (int i = 0; MORSE_TABLE[i].morse; i++) {
        if (strcmp(MORSE_TABLE[i].morse, sym) == 0) return MORSE_TABLE[i].ch;
    }
    return 0;
}

typedef struct {
    char sym[16];
    size_t sym_len;
    char text[8192];
    size_t text_len;
    double dot_ms;
    int fixed_wpm;
    double last_partial_sec;
} cw_state_t;

static void cw_flush_text(cw_state_t *st, const cw_opts_t *opts) {
    while (st->text_len > 0 && st->text[st->text_len - 1] == ' ') st->text_len--;
    if (st->text_len == 0) return;
    st->text[st->text_len] = '\0';
    double wpm = st->dot_ms > 1.0 ? (1200.0 / st->dot_ms) : 15.0;
    if (opts->cb) opts->cb(st->text, wpm, opts->user);
    if (opts->emit_json) {
        fprintf(stdout, "{\"event\":\"bulletin\",\"mode\":\"cw\",\"wpm\":%.1f,\"text\":\"", wpm);
        hf_json_escape(stdout, st->text);
        fputs("\"}\n", stdout);
        fflush(stdout);
    }
    st->text_len = 0;
    st->text[0] = '\0';
}

static void cw_emit_char(cw_state_t *st, const cw_opts_t *opts) {
    if (st->sym_len == 0) return;
    st->sym[st->sym_len] = '\0';
    char ch = morse_lookup(st->sym);
    st->sym_len = 0;
    st->sym[0] = '\0';
    if (!ch) return;
    if (st->text_len + 2 >= sizeof(st->text)) cw_flush_text(st, opts);
    st->text[st->text_len++] = ch;
    st->text[st->text_len] = '\0';

    if (opts->emit_json) {
        double now = hf_now_sec();
        if (now - st->last_partial_sec >= 1.5 && st->text_len > 0) {
            st->last_partial_sec = now;
            size_t show = st->text_len > 160 ? st->text_len - 160 : 0;
            fprintf(stdout, "{\"event\":\"partial\",\"mode\":\"cw\",\"wpm\":%.1f,\"text\":\"", 1200.0 / st->dot_ms);
            hf_json_escape(stdout, st->text + show);
            fputs("\"}\n", stdout);
            fflush(stdout);
        }
    }
}

int cw_decode_stream(FILE *in, const cw_opts_t *opts) {
    int rate = opts->rate > 0 ? opts->rate : 12000;
    double center = opts->center_hz > 0 ? opts->center_hz : 700.0;
    const int win = rate / 200; /* 5 ms energy bins */

    hf_goertzel_t g;
    hf_goertzel_init(&g, (double)rate, center);

    cw_state_t st;
    memset(&st, 0, sizeof(st));
    st.fixed_wpm = opts->wpm_hint > 3.0 ? 1 : 0;
    st.dot_ms = st.fixed_wpm ? (1200.0 / opts->wpm_hint) : 80.0; /* default ~15 WPM */
    st.last_partial_sec = hf_now_sec();

    double env_smooth = 0.0;
    double noise_floor = 0.0;
    double peak_level = 1e-4;
    int key_on = 0;
    int run_ms = 0;
    int char_emitted = 1;
    int word_emitted = 1;
    int idle_limit_ms = (opts->idle_sec > 0 ? opts->idle_sec : 20) * 1000;
    int bin_cnt = 0;

    if (opts->emit_json) {
        fprintf(stdout, "{\"event\":\"status\",\"mode\":\"cw\",\"state\":\"listening\",\"center_hz\":%.1f,\"wpm\":%.1f}\n",
                center, 1200.0 / st.dot_ms);
        fflush(stdout);
    }

    int16_t pcm[2048];
    while (!g_hf_stop) {
        size_t n = hf_read_s16(in, pcm, 2048);
        if (n == 0) break;

        for (size_t k = 0; k < n; k++) {
            double x = (double)pcm[k] / 32768.0;
            hf_goertzel_step(&g, x);
            bin_cnt++;
            if (bin_cnt < win) continue;

            double mag = sqrt(hf_goertzel_power(&g)) / (double)win;
            hf_goertzel_reset(&g);
            bin_cnt = 0;

            env_smooth = 0.45 * env_smooth + 0.55 * mag;
            if (env_smooth > peak_level) peak_level = env_smooth;
            else peak_level = 0.996 * peak_level + 0.004 * env_smooth;

            if (noise_floor == 0.0 || env_smooth < noise_floor) {
                noise_floor = 0.9 * noise_floor + 0.1 * env_smooth;
            } else {
                noise_floor = 0.999 * noise_floor + 0.001 * env_smooth;
            }

            double range = peak_level - noise_floor;
            double on_th = noise_floor + range * 0.52;
            double off_th = noise_floor + range * 0.34;
            int raw_on = (range > 0.008) && (key_on ? (env_smooth >= off_th) : (env_smooth >= on_th));

            if (raw_on == key_on) {
                run_ms += 5;
                if (!key_on) {
                    if (!char_emitted && run_ms >= (int)(st.dot_ms * 2.1)) {
                        cw_emit_char(&st, opts);
                        char_emitted = 1;
                    }
                    if (!word_emitted && st.text_len > 0 && run_ms >= (int)(st.dot_ms * 5.2)) {
                        if (st.text[st.text_len - 1] != ' ' && st.text_len + 2 < sizeof(st.text)) {
                            st.text[st.text_len++] = ' ';
                            st.text[st.text_len] = '\0';
                        }
                        word_emitted = 1;
                    }
                    if (st.text_len > 0 && run_ms >= idle_limit_ms) {
                        cw_flush_text(&st, opts);
                    }
                }
            } else {
                /* Transition debounce: ignore glitches < 15 ms */
                if (run_ms >= 15) {
                    if (key_on) {
                        double dur = (double)run_ms;
                        if (dur < st.dot_ms * 2.0) {
                            if (st.sym_len < sizeof(st.sym) - 1) st.sym[st.sym_len++] = '.';
                            if (!st.fixed_wpm) {
                                double next = 0.78 * st.dot_ms + 0.22 * dur;
                                if (next < 34.0) next = 34.0;
                                if (next > 200.0) next = 200.0;
                                st.dot_ms = next;
                            }
                        } else {
                            if (st.sym_len < sizeof(st.sym) - 1) st.sym[st.sym_len++] = '-';
                            if (!st.fixed_wpm) {
                                double est = dur / 3.0;
                                double next = 0.85 * st.dot_ms + 0.15 * est;
                                if (next < 34.0) next = 34.0;
                                if (next > 200.0) next = 200.0;
                                st.dot_ms = next;
                            }
                        }
                        char_emitted = 0;
                        word_emitted = 0;
                    }
                    key_on = raw_on;
                    run_ms = 5;
                } else {
                    run_ms += 5;
                }
            }
        }
    }

    cw_emit_char(&st, opts);
    cw_flush_text(&st, opts);
    return 0;
}

#ifndef HF_NO_MAIN
int main(int argc, char **argv) {
    hf_install_signals();
    cw_opts_t opts;
    memset(&opts, 0, sizeof(opts));
    opts.rate = 12000;
    opts.center_hz = 700.0;
    opts.wpm_hint = 0.0;
    opts.idle_sec = 20;
    opts.emit_json = 1;

    const char *in_path = "-";
    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--in") == 0 && i + 1 < argc) in_path = argv[++i];
        else if (strcmp(argv[i], "--rate") == 0 && i + 1 < argc) opts.rate = atoi(argv[++i]);
        else if (strcmp(argv[i], "--center") == 0 && i + 1 < argc) opts.center_hz = atof(argv[++i]);
        else if (strcmp(argv[i], "--wpm") == 0 && i + 1 < argc) opts.wpm_hint = atof(argv[++i]);
        else if (strcmp(argv[i], "--idle-sec") == 0 && i + 1 < argc) opts.idle_sec = atoi(argv[++i]);
    }
    FILE *in = stdin;
    if (strcmp(in_path, "-") != 0) {
        in = fopen(in_path, "rb");
        if (!in) return 1;
    }
    int rc = cw_decode_stream(in, &opts);
    if (in != stdin) fclose(in);
    return rc == 0 ? 0 : 1;
}
#endif
