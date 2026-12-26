CC ?= cc
CFLAGS ?= -O2 -Wall -Wextra -Wno-unused-parameter -std=c11
LDFLAGS ?= -lm

BINS = wefaxdecode navtexdecode rttydecode cwdecode

.PHONY: all test clean

all: $(BINS)

wefaxdecode: wefax.c common.c common.h
	$(CC) $(CFLAGS) wefax.c common.c -o $@ $(LDFLAGS)

navtexdecode: navtex.c common.c common.h
	$(CC) $(CFLAGS) navtex.c common.c -o $@ $(LDFLAGS)

rttydecode: rtty.c common.c common.h
	$(CC) $(CFLAGS) rtty.c common.c -o $@ $(LDFLAGS)

cwdecode: cw.c common.c common.h
	$(CC) $(CFLAGS) cw.c common.c -o $@ $(LDFLAGS)

hf_selftest: test_synth.c wefax.c navtex.c rtty.c cw.c common.c common.h
	$(CC) $(CFLAGS) -DHF_NO_MAIN test_synth.c wefax.c navtex.c rtty.c cw.c common.c -o $@ $(LDFLAGS)

test: all hf_selftest
	./hf_selftest

clean:
	rm -f $(BINS) hf_selftest
