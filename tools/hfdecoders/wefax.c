#define _POSIX_C_SOURCE 200809L
#include "common.h"

#include <errno.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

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

static double clampd(double x, double lo, double hi) {
    return x < lo ? lo : (x > hi ? hi : x);
}

int wefax_width_for_ioc(int ioc) {
    if (ioc <= 0) ioc = 576;
    int w = (int)(M_PI * (double)ioc);
    if (w < 64) w = 64;
    if (w > 4096) w = 4096;
    return w;
}

/* Detects horizontal phasing pulse start (percentage 0..100) from the leading phasing window. */
double wefax_detect_phase(const uint8_t *raw, size_t len, int raw_rate, int lpm) {
    if (!raw || raw_rate <= 0 || lpm <= 0) return 0.0;
    size_t line_len = (size_t)llround((double)raw_rate * 60.0 / (double)lpm);
    if (line_len < 32 || len < line_len * 3) return 0.0;

    /* Use at most the first 28 seconds (phasing interval), keeping mostly-white phasing lines. */
    size_t max_lines = (size_t)(28.0 * (double)lpm / 60.0);
    size_t total_lines = len / line_len;
    if (total_lines > max_lines) total_lines = max_lines;
    if (total_lines < 3) return 0.0;

    double *avg = calloc(line_len, sizeof(double));
    if (!avg) return 0.0;
    size_t used = 0;
    for (size_t y = 0; y < total_lines; y++) {
        const uint8_t *row = raw + y * line_len;
        double sum = 0.0;
        for (size_t x = 0; x < line_len; x++) sum += (double)row[x];
        double lmean = sum / (double)line_len;
        if (lmean < 210.0) {
            if (used >= 4) break; /* image started after phasing block */
            continue;
        }
        /* Phasing lines are ~95% white, ~5% black; ignore pure-white lines too. */
        size_t dark = 0;
        for (size_t x = 0; x < line_len; x++) {
            if (row[x] < 96) dark++;
        }
        double dark_frac = (double)dark / (double)line_len;
        if (dark_frac < 0.015 || dark_frac > 0.12) continue;
        for (size_t x = 0; x < line_len; x++) avg[x] += (double)row[x];
        used++;
    }
    if (used < 3) {
        /* Fallback: average all leading lines. */
        memset(avg, 0, line_len * sizeof(double));
        used = total_lines;
        for (size_t y = 0; y < used; y++) {
            const uint8_t *row = raw + y * line_len;
            for (size_t x = 0; x < line_len; x++) avg[x] += (double)row[x];
        }
    }
    double inv = 1.0 / (double)used;
    double sum_all = 0.0;
    for (size_t x = 0; x < line_len; x++) {
        avg[x] *= inv;
        sum_all += avg[x];
    }
    double mean_all = sum_all / (double)line_len;

    /* Standard phasing bar is ~5% black on ~95% white. */
    size_t win = line_len / 20;
    if (win < 4) win = 4;

    double cur = 0.0;
    for (size_t x = 0; x < win; x++) cur += avg[x];
    double best_val = cur;
    size_t best_pos = 0;
    for (size_t x = 1; x < line_len; x++) {
        cur += avg[(x + win - 1) % line_len] - avg[x - 1];
        if (cur < best_val) {
            best_val = cur;
            best_pos = x;
        }
    }
    double min_avg = best_val / (double)win;
    free(avg);

    /* Require a meaningful dark pulse relative to line average. */
    if (mean_all - min_avg < 25.0) return 0.0;
    return 100.0 * (double)best_pos / (double)line_len;
}

/* Renders raw.u8 into an 8-bit grayscale image with sub-pixel slant & circular shift. */
int wefax_render_raw(const uint8_t *raw, size_t len, int raw_rate,
                     int ioc, int lpm, double slant_ppm, double shift_pct,
                     int invert, double contrast,
                     uint8_t **out_img, int *out_w, int *out_h) {
    if (!raw || !out_img || !out_w || !out_h || raw_rate <= 0 || lpm <= 0) return -1;
    int width = wefax_width_for_ioc(ioc);
    double spl = (double)raw_rate * (60.0 / (double)lpm) * (1.0 + slant_ppm * 1e-6);
    if (spl < 16.0 || len < (size_t)spl) return -1;

    int height = (int)((double)(len - 1) / spl);
    if (height < 1) return -1;
    if (height > 4096) height = 4096;

    uint8_t *img = malloc((size_t)width * (size_t)height);
    if (!img) return -1;

    if (contrast <= 0.05) contrast = 1.0;
    double shift_norm = fmod(shift_pct, 100.0);
    if (shift_norm < 0.0) shift_norm += 100.0;
    double x_off = (shift_norm / 100.0) * spl;

    for (int y = 0; y < height; y++) {
        double row_start = (double)y * spl + x_off;
        uint8_t *dst = img + (size_t)y * (size_t)width;
        for (int x = 0; x < width; x++) {
            double pos = row_start + ((double)x / (double)width) * spl;
            if (pos < 0.0) pos = 0.0;
            size_t idx = (size_t)pos;
            double v;
            if (idx + 1 < len) {
                double frac = pos - (double)idx;
                v = (1.0 - frac) * (double)raw[idx] + frac * (double)raw[idx + 1];
            } else if (idx < len) {
                v = (double)raw[idx];
            } else {
                v = 255.0;
            }
            v = (v - 127.5) * contrast + 127.5;
            if (invert) v = 255.0 - v;
            dst[x] = (uint8_t)clampd(v, 0.0, 255.0);
        }
    }

    *out_img = img;
    *out_w = width;
    *out_h = height;
    return 0;
}

typedef enum {
    WF_WAIT = 0,
    WF_START_TONE = 1,
    WF_RECORD = 2
} wf_state_t;

int wefax_decode_stream(FILE *in, const wefax_opts_t *opts, wefax_result_t *res, int emit_json) {
    memset(res, 0, sizeof(*res));
    int rate = opts->rate > 0 ? opts->rate : 12000;
    double center = opts->center_hz > 0 ? opts->center_hz : 1900.0;
    double dev = opts->dev_hz > 0 ? opts->dev_hz : 400.0;
    int ioc = opts->ioc > 0 ? opts->ioc : 576;
    int lpm = opts->lpm > 0 ? opts->lpm : 120;
    int max_sec = opts->max_sec > 0 ? opts->max_sec : 900;
    int raw_rate = opts->raw_rate > 0 ? opts->raw_rate : 6000;
    int decim = rate / raw_rate;
    if (decim < 1) decim = 1;
    raw_rate = rate / decim;

    FILE *fraw = NULL;
    if (opts->out_raw && opts->out_raw[0]) {
        fraw = fopen(opts->out_raw, "wb");
        if (!fraw) {
            if (emit_json) {
                fprintf(stdout, "{\"event\":\"error\",\"message\":\"cannot open raw output: %s\"}\n", strerror(errno));
                fflush(stdout);
            }
            return -1;
        }
    }

    hf_wav_t wav;
    memset(&wav, 0, sizeof(wav));
    if (opts->out_wav && opts->out_wav[0]) {
        if (hf_wav_open(&wav, opts->out_wav, (uint32_t)rate) != 0) {
            if (fraw) fclose(fraw);
            if (emit_json) {
                fprintf(stdout, "{\"event\":\"error\",\"message\":\"cannot open wav output\"}\n");
                fflush(stdout);
            }
            return -1;
        }
    }

    hf_biquad_t bp, lpi1, lpi2, lpq1, lpq2;
    hf_biquad_bp(&bp, (double)rate, center, 1.1);
    hf_biquad_lp(&lpi1, (double)rate, 680.0, 0.7071);
    hf_biquad_lp(&lpi2, (double)rate, 680.0, 0.7071);
    hf_biquad_lp(&lpq1, (double)rate, 680.0, 0.7071);
    hf_biquad_lp(&lpq2, (double)rate, 680.0, 0.7071);

    /* Goertzel detectors on the demodulated pixel signal (at raw_rate). */
    hf_goertzel_t g300, g450, g675;
    hf_goertzel_init(&g300, (double)raw_rate, 300.0);
    hf_goertzel_init(&g450, (double)raw_rate, 450.0);
    hf_goertzel_init(&g675, (double)raw_rate, 675.0);
    const int blk_n = raw_rate / 2; /* 0.5 s blocks */
    int blk_cnt = 0;
    double blk_sum_sq = 0.0;
    int start300_hits = 0, start675_hits = 0, stop_hits = 0;

    double phase = 0.0;
    double dphase = 2.0 * M_PI * center / (double)rate;
    double prev_i = 1.0, prev_q = 0.0;
    int decim_cnt = 0;
    double decim_acc = 0.0;
    double sig_pow = 1e-6, noise_pow = 1e-6;

    wf_state_t state = opts->force ? WF_RECORD : WF_WAIT;
    res->started = opts->force ? 1 : 0;
    res->ioc = ioc;
    res->lpm = lpm;

    size_t max_raw_samples = (size_t)raw_rate * (size_t)max_sec;
    size_t phase_cap = (size_t)raw_rate * 30;
    uint8_t *phase_buf = malloc(phase_cap);
    size_t phase_len = 0;
    int phase_locked = 0;

    size_t prev_cap = (size_t)raw_rate * 1200;
    if (prev_cap > max_raw_samples) prev_cap = max_raw_samples;
    uint8_t *preview_mem = (opts->preview_path && opts->preview_path[0]) ? malloc(prev_cap) : NULL;
    size_t preview_len = 0;

    int16_t pcm[2048];
    uint8_t raw_chunk[2048];
    size_t raw_chunk_n = 0;
    double last_report = hf_now_sec();
    double last_preview = last_report;
    size_t total_raw = 0;
    size_t wait_samples = 0;

    if (emit_json) {
        fprintf(stdout, "{\"event\":\"status\",\"state\":\"%s\",\"ioc\":%d,\"lpm\":%d,\"raw_rate\":%d}\n",
                state == WF_RECORD ? "recording" : "waiting", ioc, lpm, raw_rate);
        fflush(stdout);
    }

    while (!g_hf_stop) {
        size_t n = hf_read_s16(in, pcm, 2048);
        if (n == 0) break;
        if (wav.fp) (void)hf_wav_write(&wav, pcm, n);

        for (size_t k = 0; k < n; k++) {
            double x = (double)pcm[k] / 32768.0;
            double f = hf_biquad_step(&bp, x);
            double c = cos(phase), s = sin(phase);
            phase += dphase;
            if (phase >= 2.0 * M_PI) phase -= 2.0 * M_PI;

            double di = hf_biquad_step(&lpi2, hf_biquad_step(&lpi1, f * c));
            double dq = hf_biquad_step(&lpq2, hf_biquad_step(&lpq1, -f * s));
            double mag2 = di * di + dq * dq;
            sig_pow = 0.999 * sig_pow + 0.001 * mag2;
            if (mag2 < noise_pow) noise_pow = 0.99 * noise_pow + 0.01 * mag2;
            else noise_pow = 0.9999 * noise_pow + 0.0001 * mag2;

            /* Instantaneous frequency deviation from baseband analytic signal */
            double cross = dq * prev_i - di * prev_q;
            double dot = di * prev_i + dq * prev_q;
            prev_i = di;
            prev_q = dq;
            double df = atan2(cross, dot) * ((double)rate / (2.0 * M_PI));
            double pix = clampd(((df + dev) / (2.0 * dev)) * 255.0, 0.0, 255.0);

            decim_acc += pix;
            decim_cnt++;
            if (decim_cnt < decim) continue;
            double val = decim_acc / (double)decim_cnt;
            decim_acc = 0.0;
            decim_cnt = 0;
            uint8_t byte_val = (uint8_t)clampd(val, 0.0, 255.0);

            double ac = val - 127.5;
            hf_goertzel_step(&g300, ac);
            hf_goertzel_step(&g450, ac);
            hf_goertzel_step(&g675, ac);
            blk_sum_sq += ac * ac;
            blk_cnt++;

            if (blk_cnt >= blk_n) {
                double rms = sqrt(blk_sum_sq / (double)blk_cnt);
                double denom = 0.5 * (double)blk_cnt * blk_sum_sq + 1e-9;
                double r300 = hf_goertzel_power(&g300) / denom;
                double r450 = hf_goertzel_power(&g450) / denom;
                double r675 = hf_goertzel_power(&g675) / denom;

                if (rms > 25.0 && r300 > 0.42) start300_hits++; else start300_hits = 0;
                if (rms > 25.0 && r675 > 0.42) start675_hits++; else start675_hits = 0;
                if (rms > 25.0 && r450 > 0.42) stop_hits++; else stop_hits = 0;

                if (state == WF_WAIT) {
                    if (start300_hits >= 3) {
                        state = WF_START_TONE;
                        ioc = 576;
                        res->ioc = ioc;
                        res->started = 1;
                        stop_hits = 0;
                        if (emit_json) {
                            fprintf(stdout, "{\"event\":\"start\",\"ioc\":576,\"lpm\":%d,\"tone\":300}\n", lpm);
                            fflush(stdout);
                        }
                    } else if (start675_hits >= 3) {
                        state = WF_START_TONE;
                        ioc = 288;
                        res->ioc = ioc;
                        res->started = 1;
                        stop_hits = 0;
                        if (emit_json) {
                            fprintf(stdout, "{\"event\":\"start\",\"ioc\":288,\"lpm\":%d,\"tone\":675}\n", lpm);
                            fflush(stdout);
                        }
                    }
                } else if (state == WF_START_TONE) {
                    if (r300 < 0.25 && r675 < 0.25) {
                        state = WF_RECORD;
                    }
                } else if (state == WF_RECORD && total_raw > (size_t)raw_rate * 10 && stop_hits >= 3) {
                    res->stopped = 1;
                    if (emit_json) {
                        fprintf(stdout, "{\"event\":\"stop\",\"tone\":450,\"samples\":%zu}\n", total_raw);
                        fflush(stdout);
                    }
                    g_hf_stop = 1;
                    break;
                }

                hf_goertzel_reset(&g300);
                hf_goertzel_reset(&g450);
                hf_goertzel_reset(&g675);
                blk_sum_sq = 0.0;
                blk_cnt = 0;
            }

            if (state != WF_RECORD) {
                wait_samples++;
                if (wait_samples >= max_raw_samples) {
                    g_hf_stop = 1;
                    break;
                }
                continue;
            }

            raw_chunk[raw_chunk_n++] = byte_val;
            if (raw_chunk_n == sizeof(raw_chunk)) {
                if (fraw) (void)fwrite(raw_chunk, 1, raw_chunk_n, fraw);
                raw_chunk_n = 0;
            }
            if (phase_buf && !phase_locked && phase_len < phase_cap) {
                phase_buf[phase_len++] = byte_val;
                if (phase_len == phase_cap) {
                    res->shift_pct = wefax_detect_phase(phase_buf, phase_len, raw_rate, lpm);
                    phase_locked = 1;
                    if (emit_json) {
                        fprintf(stdout, "{\"event\":\"phase\",\"shift_pct\":%.2f}\n", res->shift_pct);
                        fflush(stdout);
                    }
                }
            }
            if (preview_mem && preview_len < prev_cap) {
                preview_mem[preview_len++] = byte_val;
            }
            total_raw++;
            if (total_raw >= max_raw_samples) {
                res->stopped = 1;
                g_hf_stop = 1;
                break;
            }
        }

        double now = hf_now_sec();
        if (emit_json && now - last_report >= 3.0) {
            last_report = now;
            int lines = (int)((double)total_raw / ((double)raw_rate * 60.0 / (double)lpm));
            double snr = 10.0 * log10((sig_pow + 1e-12) / (noise_pow + 1e-12));
            if (snr < 0.0) snr = 0.0;
            res->snr_db = snr;
            fprintf(stdout, "{\"event\":\"progress\",\"state\":\"%s\",\"samples\":%zu,\"lines\":%d,\"ioc\":%d,\"lpm\":%d,\"shift_pct\":%.2f,\"snr_db\":%.1f}\n",
                    state == WF_RECORD ? "recording" : "waiting", total_raw, lines, ioc, lpm, res->shift_pct, snr);
            fflush(stdout);
        }
        if (preview_mem && preview_len > (size_t)(raw_rate * 4) && now - last_preview >= 15.0) {
            last_preview = now;
            uint8_t *img = NULL;
            int pw = 0, ph = 0;
            if (wefax_render_raw(preview_mem, preview_len, raw_rate, ioc, lpm, 0.0, res->shift_pct, 0, 1.0, &img, &pw, &ph) == 0) {
                (void)hf_write_pgm(opts->preview_path, img, pw, ph);
                free(img);
            }
        }
    }

    if (raw_chunk_n > 0 && fraw) (void)fwrite(raw_chunk, 1, raw_chunk_n, fraw);
    if (fraw) fclose(fraw);
    hf_wav_close(&wav);

    if (!phase_locked && phase_buf && phase_len > 0) {
        res->shift_pct = wefax_detect_phase(phase_buf, phase_len, raw_rate, lpm);
    }
    res->samples_raw = (int)total_raw;
    res->lines = (int)((double)total_raw / ((double)raw_rate * 60.0 / (double)lpm));
    double snr = 10.0 * log10((sig_pow + 1e-12) / (noise_pow + 1e-12));
    res->snr_db = snr > 0.0 ? snr : 0.0;

    free(phase_buf);
    free(preview_mem);

    if (emit_json) {
        fprintf(stdout, "{\"event\":\"done\",\"samples\":%d,\"lines\":%d,\"ioc\":%d,\"lpm\":%d,\"raw_rate\":%d,\"shift_pct\":%.2f,\"snr_db\":%.1f,\"stopped\":%s}\n",
                res->samples_raw, res->lines, res->ioc, res->lpm, raw_rate, res->shift_pct, res->snr_db, res->stopped ? "true" : "false");
        fflush(stdout);
    }
    return 0;
}

#ifndef HF_NO_MAIN
static int cmd_render(int argc, char **argv) {
    const char *in_raw = NULL, *out_pgm = NULL;
    int raw_rate = 6000, ioc = 576, lpm = 120, invert = 0;
    double slant_ppm = 0.0, shift_pct = 0.0, contrast = 1.0;

    for (int i = 0; i < argc; i++) {
        if (strcmp(argv[i], "--in-raw") == 0 && i + 1 < argc) in_raw = argv[++i];
        else if (strcmp(argv[i], "--out-pgm") == 0 && i + 1 < argc) out_pgm = argv[++i];
        else if (strcmp(argv[i], "--raw-rate") == 0 && i + 1 < argc) raw_rate = atoi(argv[++i]);
        else if (strcmp(argv[i], "--ioc") == 0 && i + 1 < argc) ioc = atoi(argv[++i]);
        else if (strcmp(argv[i], "--lpm") == 0 && i + 1 < argc) lpm = atoi(argv[++i]);
        else if (strcmp(argv[i], "--slant-ppm") == 0 && i + 1 < argc) slant_ppm = atof(argv[++i]);
        else if (strcmp(argv[i], "--shift-pct") == 0 && i + 1 < argc) shift_pct = atof(argv[++i]);
        else if (strcmp(argv[i], "--invert") == 0 && i + 1 < argc) invert = atoi(argv[++i]);
        else if (strcmp(argv[i], "--contrast") == 0 && i + 1 < argc) contrast = atof(argv[++i]);
    }
    if (!in_raw || !out_pgm) {
        fprintf(stderr, "usage: wefaxdecode render --in-raw FILE --out-pgm FILE [options]\n");
        return 2;
    }
    FILE *fp = fopen(in_raw, "rb");
    if (!fp) {
        fprintf(stderr, "cannot open %s: %s\n", in_raw, strerror(errno));
        return 1;
    }
    fseek(fp, 0, SEEK_END);
    long sz = ftell(fp);
    fseek(fp, 0, SEEK_SET);
    if (sz <= 0 || sz > 64L * 1024 * 1024) {
        fclose(fp);
        fprintf(stderr, "invalid raw file size: %ld\n", sz);
        return 1;
    }
    uint8_t *raw = malloc((size_t)sz);
    if (!raw || fread(raw, 1, (size_t)sz, fp) != (size_t)sz) {
        free(raw);
        fclose(fp);
        return 1;
    }
    fclose(fp);

    uint8_t *img = NULL;
    int w = 0, h = 0;
    if (wefax_render_raw(raw, (size_t)sz, raw_rate, ioc, lpm, slant_ppm, shift_pct, invert, contrast, &img, &w, &h) != 0) {
        free(raw);
        fprintf(stderr, "render failed (too few samples)\n");
        return 1;
    }
    int rc = hf_write_pgm(out_pgm, img, w, h);
    free(img);
    free(raw);
    if (rc != 0) return 1;
    fprintf(stdout, "{\"event\":\"rendered\",\"width\":%d,\"height\":%d}\n", w, h);
    return 0;
}

int main(int argc, char **argv) {
    hf_install_signals();
    if (argc >= 2 && strcmp(argv[1], "render") == 0) {
        return cmd_render(argc - 2, argv + 2);
    }

    wefax_opts_t opts;
    memset(&opts, 0, sizeof(opts));
    opts.in_path = "-";
    opts.rate = 12000;
    opts.center_hz = 1900.0;
    opts.dev_hz = 400.0;
    opts.ioc = 576;
    opts.lpm = 120;
    opts.max_sec = 900;
    opts.raw_rate = 6000;

    int start = (argc >= 2 && strcmp(argv[1], "decode") == 0) ? 2 : 1;
    for (int i = start; i < argc; i++) {
        if (strcmp(argv[i], "--in") == 0 && i + 1 < argc) opts.in_path = argv[++i];
        else if (strcmp(argv[i], "--out-raw") == 0 && i + 1 < argc) opts.out_raw = argv[++i];
        else if (strcmp(argv[i], "--out-wav") == 0 && i + 1 < argc) opts.out_wav = argv[++i];
        else if (strcmp(argv[i], "--preview") == 0 && i + 1 < argc) opts.preview_path = argv[++i];
        else if (strcmp(argv[i], "--rate") == 0 && i + 1 < argc) opts.rate = atoi(argv[++i]);
        else if (strcmp(argv[i], "--center") == 0 && i + 1 < argc) opts.center_hz = atof(argv[++i]);
        else if (strcmp(argv[i], "--dev") == 0 && i + 1 < argc) opts.dev_hz = atof(argv[++i]);
        else if (strcmp(argv[i], "--ioc") == 0 && i + 1 < argc) opts.ioc = atoi(argv[++i]);
        else if (strcmp(argv[i], "--lpm") == 0 && i + 1 < argc) opts.lpm = atoi(argv[++i]);
        else if (strcmp(argv[i], "--max-sec") == 0 && i + 1 < argc) opts.max_sec = atoi(argv[++i]);
        else if (strcmp(argv[i], "--raw-rate") == 0 && i + 1 < argc) opts.raw_rate = atoi(argv[++i]);
        else if (strcmp(argv[i], "--force") == 0) opts.force = 1;
    }

    FILE *in = stdin;
    if (opts.in_path && strcmp(opts.in_path, "-") != 0) {
        in = fopen(opts.in_path, "rb");
        if (!in) {
            fprintf(stderr, "cannot open %s: %s\n", opts.in_path, strerror(errno));
            return 1;
        }
    }
    wefax_result_t res;
    int rc = wefax_decode_stream(in, &opts, &res, 1);
    if (in != stdin) fclose(in);
    return rc == 0 ? 0 : 1;
}
#endif
