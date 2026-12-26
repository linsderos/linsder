#ifndef HF_COMMON_H
#define HF_COMMON_H

#include <signal.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

extern volatile sig_atomic_t g_hf_stop;

void hf_install_signals(void);
void hf_json_escape(FILE *out, const char *s);
size_t hf_read_s16(FILE *in, int16_t *buf, size_t max_samples);
int hf_write_pgm(const char *path, const uint8_t *img, int w, int h);
double hf_now_sec(void);

typedef struct {
    FILE *fp;
    uint32_t sample_rate;
    uint32_t data_bytes;
} hf_wav_t;

int hf_wav_open(hf_wav_t *w, const char *path, uint32_t sample_rate);
int hf_wav_write(hf_wav_t *w, const int16_t *samples, size_t count);
void hf_wav_close(hf_wav_t *w);

typedef struct {
    double b0, b1, b2, a1, a2;
    double z1, z2;
} hf_biquad_t;

void hf_biquad_lp(hf_biquad_t *b, double fs, double fc, double q);
void hf_biquad_bp(hf_biquad_t *b, double fs, double fc, double q);
void hf_biquad_reset(hf_biquad_t *b);
static inline double hf_biquad_step(hf_biquad_t *b, double x) {
    double y = b->b0 * x + b->z1;
    b->z1 = b->b1 * x - b->a1 * y + b->z2;
    b->z2 = b->b2 * x - b->a2 * y;
    return y;
}

typedef struct {
    double coeff;
    double s1, s2;
} hf_goertzel_t;

void hf_goertzel_init(hf_goertzel_t *g, double fs, double freq_hz);
void hf_goertzel_reset(hf_goertzel_t *g);
static inline void hf_goertzel_step(hf_goertzel_t *g, double x) {
    double s0 = x + g->coeff * g->s1 - g->s2;
    g->s2 = g->s1;
    g->s1 = s0;
}
double hf_goertzel_power(const hf_goertzel_t *g);

/* ITA2/Baudot decoder: returns ASCII char, 0 for shift/null control codes. */
char hf_ita2_char(uint8_t code, int *figs);

/* Encoder helper (used by self-tests). */
uint8_t hf_ascii_to_ita2(char c, int *want_figs);

#endif
