#define _POSIX_C_SOURCE 200809L
#include "common.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

/* Forward declarations to functions defined in wefax.c, navtex.c, rtty.c, cw.c (-DHF_NO_MAIN). */
typedef struct {
    const char *in_path;
    const char *out_raw;
    const char *out_wav;
    const char *preview_path;
    int rate;
    double center_hz;
    double dev_hz;
    int ioc;
    int lpm;
    int max_sec;
    int force;
    int raw_rate;
} wefax_opts_t;

typedef struct {
    int samples_raw;
    int ioc;
    int lpm;
    int lines;
    double shift_pct;
    double snr_db;
    int started;
    int stopped;
} wefax_result_t;

int wefax_decode_stream(FILE *in, const wefax_opts_t *opts, wefax_result_t *res, int emit_json);
int wefax_render_raw(const uint8_t *raw, size_t len, int raw_rate,
                     int ioc, int lpm, double slant_ppm, double shift_pct,
                     int invert, double contrast,
                     uint8_t **out_img, int *out_w, int *out_h);

int navtex_ccir_valid(uint8_t code);
uint8_t navtex_ita2_to_ccir(uint8_t ita2);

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
int navtex_decode_stream(FILE *in, const navtex_opts_t *opts);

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
int rtty_decode_stream(FILE *in, const rtty_opts_t *opts);

typedef void (*cw_msg_cb_t)(const char *text, double wpm, void *user);
typedef struct {
    int rate;
    double center_hz;
    double wpm_hint;
    int idle_sec;
    int emit_json;
    cw_msg_cb_t cb;
    void *user;
} cw_opts_t;
int cw_decode_stream(FILE *in, const cw_opts_t *opts);

static void write_s16(FILE *fp, double x) {
    if (x > 1.0) x = 1.0;
    if (x < -1.0) x = -1.0;
    int16_t s = (int16_t)llround(x * 26000.0);
    uint8_t b[2] = {(uint8_t)(s & 0xff), (uint8_t)((s >> 8) & 0xff)};
    (void)fwrite(b, 1, 2, fp);
}

static int test_wefax(void) {
    g_hf_stop = 0;
    const int rate = 12000;
    const double center = 1900.0, dev = 400.0;
    const int lpm = 120;
    const int raw_rate = 6000;
    const int spl_in = rate * 60 / lpm; /* 6000 samples/line */
    const double slant_ppm = 120.0;

    FILE *fp = tmpfile();
    if (!fp) return 1;

    double ph = 0.0;
    /* 1. 4 s of 300 Hz start tone */
    for (int i = 0; i < rate * 4; i++) {
        double t = (double)i / rate;
        double f = center + dev * (sin(2.0 * M_PI * 300.0 * t) >= 0 ? 1.0 : -1.0);
        ph += 2.0 * M_PI * f / rate;
        write_s16(fp, sin(ph));
    }
    /* 2. 12 lines (6 s) phasing with 5% black bar at 37% phase */
    for (int i = 0; i < spl_in * 12; i++) {
        int col = i % spl_in;
        double p = (double)col / (double)spl_in;
        double lum = (p >= 0.37 && p < 0.42) ? 0.0 : 1.0;
        double f = (center - dev) + lum * 2.0 * dev;
        ph += 2.0 * M_PI * f / rate;
        write_s16(fp, sin(ph));
    }
    /* 3. 40 lines of chart content (light gray background with dark vertical bar at 15% + slant) */
    double slanted_spl = (double)spl_in * (1.0 + slant_ppm * 1e-6);
    for (int i = 0; i < (int)(slanted_spl * 40.0); i++) {
        int line = (int)((double)i / slanted_spl);
        double p = fmod((double)i / slanted_spl, 1.0);
        double lum = (p >= 0.15 && p < 0.18) ? 0.0 : (0.65 + 0.25 * sin(p * 18.0 + line * 0.4));
        if (lum > 1.0) lum = 1.0;
        if (lum < 0.0) lum = 0.0;
        double f = (center - dev) + lum * 2.0 * dev;
        ph += 2.0 * M_PI * f / rate;
        write_s16(fp, sin(ph));
    }
    /* 4. 4 s of 450 Hz stop tone */
    for (int i = 0; i < rate * 4; i++) {
        double t = (double)i / rate;
        double f = center + dev * (sin(2.0 * M_PI * 450.0 * t) >= 0 ? 1.0 : -1.0);
        ph += 2.0 * M_PI * f / rate;
        write_s16(fp, sin(ph));
    }
    rewind(fp);

    const char *raw_path = "/tmp/hf_selftest_wefax.u8";
    wefax_opts_t opts = {
        .out_raw = raw_path, .rate = rate, .center_hz = center, .dev_hz = dev,
        .ioc = 576, .lpm = lpm, .max_sec = 60, .raw_rate = raw_rate
    };
    wefax_result_t res;
    wefax_decode_stream(fp, &opts, &res, 0);
    fclose(fp);

    int ok = 1;
    if (!res.started || res.ioc != 576 || !res.stopped) {
        fprintf(stderr, "FAIL wefax state: started=%d ioc=%d stopped=%d\n", res.started, res.ioc, res.stopped);
        ok = 0;
    }
    if (fabs(res.shift_pct - 37.0) > 2.5) {
        fprintf(stderr, "FAIL wefax phase: got %.2f%% want ~37%%\n", res.shift_pct);
        ok = 0;
    }

    FILE *rf = fopen(raw_path, "rb");
    if (!rf) return 1;
    fseek(rf, 0, SEEK_END);
    long sz = ftell(rf);
    fseek(rf, 0, SEEK_SET);
    uint8_t *raw = malloc((size_t)sz);
    (void)fread(raw, 1, (size_t)sz, rf);
    fclose(rf);
    remove(raw_path);

    uint8_t *img = NULL;
    int w = 0, h = 0;
    if (wefax_render_raw(raw, (size_t)sz, raw_rate, 576, lpm, slant_ppm, 0.0, 0, 1.0, &img, &w, &h) != 0) {
        fprintf(stderr, "FAIL wefax render\n");
        free(raw);
        return 1;
    }
    if (w != 1809) {
        fprintf(stderr, "FAIL wefax width: got %d want 1809\n", w);
        ok = 0;
    }
    /* Verify rendered dark bar sits vertically aligned near column 0.15*w on rows 18 and 38 */
    int c1 = 0, c2 = 0;
    for (int x = 1; x < w; x++) {
        if (img[18 * w + x] < img[18 * w + c1]) c1 = x;
        if (img[38 * w + x] < img[38 * w + c2]) c2 = x;
    }
    if (h > 40 && abs(c1 - c2) > 4) {
        fprintf(stderr, "FAIL wefax slant alignment: c1=%d c2=%d\n", c1, c2);
        ok = 0;
    }
    free(img);
    free(raw);
    if (ok) printf("PASS wefax (ioc=%d shift=%.1f%% width=%d h=%d)\n", res.ioc, res.shift_pct, w, h);
    return ok ? 0 : 1;
}

typedef struct {
    char header[16];
    char body[2048];
    int count;
} capture_t;

static void on_navtex(const char *h, const char *b, void *u) {
    capture_t *c = u;
    snprintf(c->header, sizeof(c->header), "%s", h);
    snprintf(c->body, sizeof(c->body), "%s", b);
    c->count++;
}

static void emit_ccir_sym(FILE *fp, double *ph, int rate, double f_mark, double f_space, uint8_t sym, int corrupt_bit) {
    int spb = rate / 100;
    for (int b = 0; b < 7; b++) {
        int bit = (sym >> b) & 1;
        if (b == corrupt_bit) bit ^= 1; /* inject single-bit error to test FEC */
        double f = bit ? f_mark : f_space;
        for (int i = 0; i < spb; i++) {
            *ph += 2.0 * M_PI * f / rate;
            write_s16(fp, sin(*ph));
        }
    }
}

static int test_navtex(void) {
    g_hf_stop = 0;
    const int rate = 12000;
    const double fm = 1085.0, fs = 915.0;
    FILE *fp = tmpfile();
    if (!fp) return 1;
    double ph = 0.0;

    const char *msg = "ZCZC IA42\r\nGALE WARNING NORTH SEA\r\nNNNN\r\n";
    uint8_t syms[128];
    int nsym = 0;
    int cur_figs = 0;
    syms[nsym++] = 0x5A; /* LTRS */
    for (const char *p = msg; *p; p++) {
        int wf = cur_figs;
        uint8_t it = hf_ascii_to_ita2(*p, &wf);
        if (it == 0) continue;
        if (*p != ' ' && *p != '\r' && *p != '\n' && wf != cur_figs) {
            syms[nsym++] = wf ? 0x36 : 0x5A;
            cur_figs = wf;
        }
        syms[nsym++] = navtex_ita2_to_ccir(it);
    }
    /* Pad with null for FEC drain */
    for (int i = 0; i < 6; i++) syms[nsym++] = 0x6A;

    /* 1. Phasing: Alpha (DX) / Beta (RX) pairs */
    for (int i = 0; i < 16; i++) {
        emit_ccir_sym(fp, &ph, rate, fm, fs, 0x0F, -1);
        emit_ccir_sym(fp, &ph, rate, fm, fs, 0x33, -1);
    }
    /* 2. Interleaved DX(k), RX(k-2) with injected DX errors on every 5th symbol */
    for (int k = 0; k < nsym; k++) {
        int corrupt = (k % 5 == 2) ? 3 : -1;
        emit_ccir_sym(fp, &ph, rate, fm, fs, syms[k], corrupt);
        uint8_t rx = (k >= 2) ? syms[k - 2] : 0x0F;
        emit_ccir_sym(fp, &ph, rate, fm, fs, rx, -1);
    }
    rewind(fp);

    capture_t cap;
    memset(&cap, 0, sizeof(cap));
    navtex_opts_t opts = {.rate = rate, .center_hz = 1000.0, .shift_hz = 170.0, .cb = on_navtex, .user = &cap};
    navtex_decode_stream(fp, &opts);
    fclose(fp);

    if (cap.count == 0 || strcmp(cap.header, "IA42") != 0 || strstr(cap.body, "GALE WARNING NORTH SEA") == NULL) {
        fprintf(stderr, "FAIL navtex: count=%d hdr='%s' body='%s'\n", cap.count, cap.header, cap.body);
        return 1;
    }
    printf("PASS navtex (hdr=%s body='%s')\n", cap.header, cap.body);
    return 0;
}

static void on_rtty(const char *t, void *u) {
    capture_t *c = u;
    snprintf(c->body, sizeof(c->body), "%s", t);
    c->count++;
}

static int run_rtty_case(double baud, double shift, int reverse) {
    g_hf_stop = 0;
    const int rate = 12000;
    const double center = 1500.0;
    double fm = reverse ? center - shift * 0.5 : center + shift * 0.5;
    double fs = reverse ? center + shift * 0.5 : center - shift * 0.5;
    int spb = (int)llround((double)rate / baud);
    FILE *fp = tmpfile();
    if (!fp) return 1;
    double ph = 0.0;

    /* Lead-in mark tone */
    for (int i = 0; i < spb * 10; i++) { ph += 2.0 * M_PI * fm / rate; write_s16(fp, sin(ph)); }

    const char *msg = "DWD WIND 25KT NW NNNN";
    int figs = 0;
    uint8_t stream[128];
    int n = 0;
    stream[n++] = 31; /* LTRS */
    for (const char *p = msg; *p; p++) {
        int wf = figs;
        uint8_t c = hf_ascii_to_ita2(*p, &wf);
        if (!c) continue;
        if (*p != ' ' && wf != figs) { stream[n++] = wf ? 27 : 31; figs = wf; }
        stream[n++] = c;
    }
    for (int j = 0; j < n; j++) {
        /* start bit (space) */
        for (int i = 0; i < spb; i++) { ph += 2.0 * M_PI * fs / rate; write_s16(fp, sin(ph)); }
        for (int b = 0; b < 5; b++) {
            double f = ((stream[j] >> b) & 1) ? fm : fs;
            for (int i = 0; i < spb; i++) { ph += 2.0 * M_PI * f / rate; write_s16(fp, sin(ph)); }
        }
        /* 2 stop bits (mark) */
        for (int i = 0; i < spb * 2; i++) { ph += 2.0 * M_PI * fm / rate; write_s16(fp, sin(ph)); }
    }
    for (int i = 0; i < spb * 10; i++) { ph += 2.0 * M_PI * fm / rate; write_s16(fp, sin(ph)); }
    rewind(fp);

    capture_t cap;
    memset(&cap, 0, sizeof(cap));
    rtty_opts_t opts = {
        .rate = rate, .center_hz = center, .shift_hz = shift, .baud = baud,
        .reverse = reverse, .uos = 1, .idle_sec = 5, .cb = on_rtty, .user = &cap
    };
    rtty_decode_stream(fp, &opts);
    fclose(fp);

    if (cap.count == 0 || strstr(cap.body, "DWD WIND 25KT NW") == NULL) {
        fprintf(stderr, "FAIL rtty (%.2f/%.0f rev=%d): '%s'\n", baud, shift, reverse, cap.body);
        return 1;
    }
    printf("PASS rtty (%.2f/%.0f rev=%d -> '%s')\n", baud, shift, reverse, cap.body);
    return 0;
}

static void on_cw(const char *t, double wpm, void *u) {
    capture_t *c = u;
    snprintf(c->body, sizeof(c->body), "%s", t);
    c->count++;
    (void)wpm;
}

static int run_cw_case(double wpm) {
    g_hf_stop = 0;
    const int rate = 12000;
    const double freq = 700.0;
    int dot_s = (int)llround((1.2 / wpm) * rate);
    FILE *fp = tmpfile();
    if (!fp) return 1;
    double ph = 0.0;

    /* Silence lead-in */
    for (int i = 0; i < rate / 2; i++) write_s16(fp, 0.0);

    const char *msg[] = {"-.-.", "--.-", " ", "-..", ".", " ", "-", ".", "...", "-", NULL}; /* CQ DE TEST */
    for (int k = 0; msg[k]; k++) {
        if (strcmp(msg[k], " ") == 0) {
            for (int i = 0; i < dot_s * 4; i++) write_s16(fp, 0.0); /* total 7 dots with trailing 3 */
            continue;
        }
        for (const char *s = msg[k]; *s; s++) {
            int dur = (*s == '.') ? dot_s : dot_s * 3;
            for (int i = 0; i < dur; i++) {
                ph += 2.0 * M_PI * freq / rate;
                write_s16(fp, sin(ph));
            }
            for (int i = 0; i < dot_s; i++) write_s16(fp, 0.0);
        }
        for (int i = 0; i < dot_s * 2; i++) write_s16(fp, 0.0); /* total 3 dots between chars */
    }
    for (int i = 0; i < rate; i++) write_s16(fp, 0.0);
    rewind(fp);

    capture_t cap;
    memset(&cap, 0, sizeof(cap));
    cw_opts_t opts = {.rate = rate, .center_hz = freq, .wpm_hint = 0.0, .idle_sec = 5, .cb = on_cw, .user = &cap};
    cw_decode_stream(fp, &opts);
    fclose(fp);

    if (cap.count == 0 || strcmp(cap.body, "CQ DE TEST") != 0) {
        fprintf(stderr, "FAIL cw (%.0f wpm): got '%s'\n", wpm, cap.body);
        return 1;
    }
    printf("PASS cw (%.0f wpm -> '%s')\n", wpm, cap.body);
    return 0;
}

int main(void) {
    int fails = 0;
    fails += test_wefax();
    fails += test_navtex();
    fails += run_rtty_case(50.0, 450.0, 0);
    fails += run_rtty_case(45.45, 170.0, 0);
    fails += run_rtty_case(50.0, 450.0, 1);
    fails += run_cw_case(15.0);
    fails += run_cw_case(20.0);
    if (fails) {
        fprintf(stderr, "FAILED %d test(s)\n", fails);
        return 1;
    }
    printf("ALL hfdecoders self-tests passed\n");
    return 0;
}
