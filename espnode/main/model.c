#include "model.h"

// High pulses in microseconds. Ignore the short release transient before the response.
dht_result_t decode_dht(const uint16_t *high, size_t n, sample_t *s) {
    if (n && high[0] < 60) {
        high++;
        n--;
    }
    if (n != 41 || high[0] < 60 || high[0] > 105)
        return DHT_TIMING;
    uint8_t bytes[5] = {0};
    for (int i = 0; i < 40; i++) {
        int us = high[i + 1];
        if (us < 12 || (us > 42 && us < 53) || us > 95)
            return DHT_TIMING;
        bytes[i / 8] = (bytes[i / 8] << 1) | (us >= 53);
    }
    if ((uint8_t)(bytes[0] + bytes[1] + bytes[2] + bytes[3]) != bytes[4])
        return DHT_CHECKSUM;
    // DHT11 integer and decimal bytes, not DHT22 16-bit tenths.
    if (bytes[1] > 9 || (bytes[3] & 127) > 9)
        return DHT_INVALID;
    float humidity = bytes[0] + bytes[1] / 10.f;
    float temp = bytes[2] + (bytes[3] & 127) / 10.f;
    if (bytes[3] & 128)
        temp = -temp;
    if (humidity > 100 || temp < -40 || temp > 80)
        return DHT_INVALID;
    s->temperature = temp;
    s->humidity = humidity;
    return DHT_OK;
}

// Sort a complete batch in place. Only the median goes to calibration and ENV.
void summarize_adc(analog_t *a, int samples[ADC_BATCH_SIZE]) {
    for (int i = 1; i < ADC_BATCH_SIZE; i++) {
        int n = samples[i];
        int j = i;
        while (j && samples[j - 1] > n) {
            samples[j] = samples[j - 1];
            --j;
        }
        samples[j] = n;
    }
    a->min = samples[0];
    a->raw = samples[ADC_BATCH_SIZE / 2];
    a->max = samples[ADC_BATCH_SIZE - 1];
    a->valid = true;
}

// 1 complete line, -1 rejected line, 0 incomplete. Discard through LF on overflow.
int frame_push(frame_t *f, char c) {
    if (c == '\n') {
        f->line[f->used] = 0;
        f->used = 0;
        bool reject = f->discard;
        f->discard = false;
        return reject ? -1 : 1;
    }
    if (!c || f->used == FRAME_MAX)
        f->discard = true;
    if (!f->discard)
        f->line[f->used++] = c;
    return 0;
}

void remove_oldest(backlog_t *q) {
    q->head = (q->head + 1) % QUEUE_MAX;
    q->count--;
}

void offer(backlog_t *q, const sample_t *s, unsigned cap) {
    if (!s->utc_ms)
        return;
    if (q->count >= cap) {
        remove_oldest(q);
        q->drops++;
    }
    q->items[(q->head + q->count++) % QUEUE_MAX] = *s;
}

void expire(backlog_t *q, int64_t now, int age) {
    while (q->count && now - q->items[q->head].tick_ms >= age * 1000LL) {
        q->expired++;
        remove_oldest(q);
    }
}
