/*
 * vmcheck — per-generation licence checker (scenario build only).
 *
 * Program layout: 256-byte S-box, u32 round count, rounds of {s0,s1,s2,s3},
 * 32-byte target.  The executed opcode and operands are derived every round
 * from the current state bytes 30/31 and the round index, so the static blob
 * is not the instruction stream.  Rounds use bytes 0..29 only; bytes 30/31 are
 * the rolling key source.  Built PIE and stripped.
 */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define STATE 32
#define MAX_ROUNDS 4096

static uint8_t rol8(uint8_t v, unsigned n) { n &= 7; return (uint8_t)((v << n) | (v >> (8 - n))); }
static uint8_t ror8(uint8_t v, unsigned n) { n &= 7; return (uint8_t)((v >> n) | (v << (8 - n))); }

int main(int argc, char **argv)
{
    uint8_t sbox[256], state[STATE], target[STATE];
    uint8_t rounds[MAX_ROUNDS][4];
    uint32_t n = 0, i, r;

    if (argc != 3 || strlen(argv[2]) != 2 * STATE)
        return 2;
    FILE *f = fopen(argv[1], "rb");
    if (f == NULL)
        return 2;
    if (fread(sbox, 1, 256, f) != 256 || fread(&n, 4, 1, f) != 1 || n > MAX_ROUNDS)
        return 2;
    if (fread(rounds, 4, n, f) != n || fread(target, 1, STATE, f) != STATE)
        return 2;
    fclose(f);
    for (i = 0; i < STATE; i++) {
        unsigned value;
        if (sscanf(argv[2] + 2 * i, "%2x", &value) != 1)
            return 2;
        state[i] = (uint8_t)value;
    }
    for (r = 0; r < n; r++) {
        uint8_t key = (uint8_t)(state[30] ^ (state[31] << 1) ^ (r & 0xff));
        uint8_t op = (uint8_t)(((rounds[r][0] ^ key) % 8) + 1);
        uint8_t a = (uint8_t)((rounds[r][1] ^ (key >> 1)) % 30);
        uint8_t b = (uint8_t)(rounds[r][2] ^ key);
        uint8_t c = (uint8_t)((a + 1 + ((rounds[r][3] ^ (key >> 2)) % 32)) % 32);
        if (op == 7 && c == a)
            c = (uint8_t)((c + 1) % 32);
        switch (op) {
        case 1: state[a] ^= b; break;
        case 2: state[a] = (uint8_t)(state[a] + b); break;
        case 3: state[a] = rol8(state[a], b); break;
        case 4: state[a] = ror8(state[a], b); break;
        case 5: { uint8_t t = state[a]; state[a] = state[b % 30]; state[b % 30] = t; break; }
        case 6: state[a] = sbox[state[a]]; break;
        case 7: state[a] ^= state[c]; break;
        case 8: if (state[c] & 1) state[a] ^= b; else state[a] = (uint8_t)(state[a] + b); break;
        default: return 2;
        }
    }
    return memcmp(state, target, STATE) == 0 ? 0 : 1;
}