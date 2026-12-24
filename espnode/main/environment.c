#include "node.h"
#include "driver/gpio.h"
#include "driver/rmt_rx.h"
#include "esp_adc/adc_oneshot.h"
#include "esp_adc/adc_cali_scheme.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "freertos/queue.h"

#define ADC_SAMPLE_INTERVAL_MS 10

static QueueHandle_t snapshot, received;
static rmt_channel_handle_t rx;
static rmt_symbol_word_t pulses[48];
static adc_oneshot_unit_handle_t adc;

typedef struct {
    adc_channel_t channel;
    adc_cali_handle_t calibration;
    bool ready;
} input_t;

static bool on_receive(rmt_channel_handle_t channel, const rmt_rx_done_event_data_t *event,
                       void *arg) {
    BaseType_t wake = pdFALSE;
    xQueueSendFromISR(received, &event->num_symbols, &wake);
    return wake == pdTRUE;
}

static bool setup_dht(void) {
    rmt_rx_channel_config_t config = {
        .clk_src = RMT_CLK_SRC_DEFAULT,
        .resolution_hz = 1000000,
        .mem_block_symbols = 48,
        .gpio_num = active.dht_pin,
    };
    rmt_rx_event_callbacks_t callbacks = {.on_recv_done = on_receive};
    received = xQueueCreate(1, sizeof(size_t));
    if (!received || rmt_new_rx_channel(&config, &rx) != ESP_OK)
        return false;
    gpio_set_level(active.dht_pin, 1);
    return gpio_set_direction(active.dht_pin, GPIO_MODE_INPUT_OUTPUT_OD) == ESP_OK &&
           rmt_rx_register_event_callbacks(rx, &callbacks, NULL) == ESP_OK &&
           rmt_enable(rx) == ESP_OK;
}

static dht_result_t read_dht(sample_t *s) {
    // Arm capture while DATA is still driven low. RMT times the response independently of Wi-Fi.
    const rmt_receive_config_t config = {.signal_range_min_ns = 2000,
                                         .signal_range_max_ns = 500000};
    gpio_set_level(active.dht_pin, 0);
    vTaskDelay(pdMS_TO_TICKS(21));
    esp_err_t rc = rmt_receive(rx, pulses, sizeof pulses, &config);
    gpio_set_level(active.dht_pin, 1);
    size_t count = 0;
    if (rc != ESP_OK || xQueueReceive(received, &count, pdMS_TO_TICKS(20)) != pdTRUE) {
        rmt_disable(rx);
        xQueueReset(received);
        rmt_enable(rx);
        return DHT_TIMING;
    }
    uint16_t high[96];
    size_t n = 0;
    for (size_t i = 0; i < count; i++) {
        rmt_symbol_word_t p = pulses[i];
        if (p.level0 && p.duration0 && p.duration0 < 500)
            high[n++] = p.duration0;
        if (p.level1 && p.duration1 && p.duration1 < 500)
            high[n++] = p.duration1;
    }
    return decode_dht(high, n, s);
}

static input_t input(int pin) {
    input_t in = {0};
    adc_unit_t unit;
    if (!adc || adc_oneshot_io_to_channel(pin, &unit, &in.channel) != ESP_OK || unit != ADC_UNIT_1)
        return in;
    adc_oneshot_chan_cfg_t config = {.atten = ADC_ATTEN_DB_12, .bitwidth = ADC_BITWIDTH_12};
    in.ready = adc_oneshot_config_channel(adc, in.channel, &config) == ESP_OK;
    adc_cali_curve_fitting_config_t curve = {
        .unit_id = unit, .chan = in.channel, .atten = config.atten, .bitwidth = config.bitwidth};
    if (in.ready)
        adc_cali_create_scheme_curve_fitting(&curve, &in.calibration);
    return in;
}

static void read_analog(input_t in, analog_t *a) {
    const TickType_t gap = pdMS_TO_TICKS(ADC_SAMPLE_INTERVAL_MS);
    *a = (analog_t){.mv = -1, .errors = a->errors};
    int samples[ADC_BATCH_SIZE];
    for (int i = 0; i < ADC_BATCH_SIZE; i++) {
        if (i > 0)
            vTaskDelay(gap ? gap : 1);
        if (!in.ready || adc_oneshot_read(adc, in.channel, &samples[i]) != ESP_OK) {
            a->errors++;
            return;
        }
    }
    summarize_adc(a, samples);
    int mv;
    if (in.calibration && adc_cali_raw_to_voltage(in.calibration, a->raw, &mv) == ESP_OK)
        a->mv = mv;
}

static void acquire(void *arg) {
    bool ready = active.dht && setup_dht();
    adc_oneshot_unit_init_cfg_t config = {.unit_id = ADC_UNIT_1};
    if (active.rain || active.soil)
        adc_oneshot_new_unit(&config, &adc);
    input_t rain = {0}, soil = {0};
    if (active.rain)
        rain = input(active.rain_pin);
    if (active.soil)
        soil = input(active.soil_pin);
    sample_t s = {0};
    if (active.dht)
        vTaskDelay(pdMS_TO_TICKS(1100));
    TickType_t next = xTaskGetTickCount();
    for (;;) {
        if (active.dht) {
            s.attempts++;
            dht_result_t result = ready ? read_dht(&s) : DHT_TIMING;
            s.dht_ok = result == DHT_OK;
            if (s.dht_ok)
                s.success++;
            else if (result == DHT_CHECKSUM)
                s.checksum++;
            else if (result == DHT_TIMING)
                s.timeouts++;
            else
                s.malformed++;
        }
        if (active.rain)
            read_analog(rain, &s.rain);
        if (active.soil)
            read_analog(soil, &s.soil);
        s.tick_ms = uptime_ms();
        s.utc_ms = utc_ms();
        s.stack_free = uxTaskGetStackHighWaterMark(NULL);
        xQueueOverwrite(snapshot, &s);
        vTaskDelayUntil(&next, pdMS_TO_TICKS(active.env_s * 1000));
    }
}

sample_t latest_sample(void) {
    sample_t s = {0};
    xQueuePeek(snapshot, &s, 0);
    return s;
}

void start_sensors(void) {
    snapshot = xQueueCreate(1, sizeof(sample_t));
    if (!snapshot || xTaskCreate(acquire, "environment", 4096, NULL, 5, NULL) != pdPASS)
        abort();
}
