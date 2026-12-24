#include "node.h"
#include <assert.h>
#include <stdio.h>
#include <string.h>

settings_t active, stored;
char session_id[33] = "session-bench-b";
bool configured;
static int64_t now = 128000;
static int writes;
static bool broken;
static sample_t snapshot;

int64_t uptime_ms(void) { return now; }
sample_t latest_sample(void) { return snapshot; }
cJSON *network_status(void) { return cJSON_CreateObject(); }
cJSON *device_info(void) { return cJSON_CreateObject(); }
bool persist(const settings_t *s) {
    if (broken)
        return false;
    writes++;
    stored = s ? *s : defaults();
    return true;
}

static void exchange(const char *line, bool unlocked, bool expected, bool reboot) {
    bool restart = false;
    cJSON *reply = request(line, unlocked, &restart);
    assert(cJSON_IsTrue(cJSON_GetObjectItem(reply, "ok")) == expected && restart == reboot);
    char *text = cJSON_PrintUnformatted(reply);
    assert(!strstr(text, "SECRET") && !strstr(text, "password"));
    cJSON_free(text);
    cJSON_Delete(reply);
}

static void configuration(void) {
    active = defaults();
    const char *set =
        "{\"v\":1,\"id\":4,\"op\":\"set_config\",\"config\":{\"ssid\":\"test\","
        "\"host\":\"test.example\",\"username\":\"test\",\"wifi_password\":\"SECRET-wifi\","
        "\"mqtt_password\":\"SECRET-mqtt\"}}";
    const char *save = "{\"v\":1,\"id\":5,\"op\":\"save\",\"stage\":4}";
    exchange("", true, false, false);
    exchange("{", true, false, false);
    exchange("{\"id\":1,\"op\":\"hello\",\"v\":2}", true, false, false);
    exchange(set, false, false, false);
    exchange(save, true, false, false);
    exchange(set, true, true, false);
    now += 31000;
    exchange(save, true, false, false);
    exchange(set, true, true, false);
    exchange(save, true, true, true);
    assert(writes == 1 && valid_settings(&stored));
    active = stored;
    configured = true;
    exchange("{\"id\":2,\"op\":\"get_config\",\"v\":1}", true, true, false);
    exchange("{\"id\":4,\"op\":\"set_config\",\"v\":1,\"config\":{\"host\":\"other.example\"}}",
             true, false, false);
    exchange("{\"id\":4,\"op\":\"set_config\",\"v\":1,\"config\":{\"rain_pin\":3}}", true, false,
             false);
    exchange("{\"id\":4,\"op\":\"set_config\",\"v\":1,\"config\":{\"rain_pin\":6}}", true, false,
             false);
    exchange("{\"id\":4,\"op\":\"set_config\",\"v\":1,\"config\":{\"env_s\":1.5}}", true, false,
             false);
    exchange(save, true, false, false);
    const char *change = "{\"id\":4,\"op\":\"set_config\",\"v\":1,\"config\":{\"env_s\":8}}";
    exchange(change, true, true, false);
    broken = true;
    exchange(save, true, false, false);
    assert(stored.env_s == 5);
    broken = false;
    exchange(change, true, true, false);
    exchange(save, true, true, true);
    assert(stored.env_s == 8 && !strcmp(stored.mqtt_password, "SECRET-mqtt"));
    exchange("{\"id\":2,\"op\":\"factory_reset\",\"v\":1}", true, false, false);
    exchange("{\"id\":2,\"op\":\"factory_reset\",\"v\":1,\"confirm\":\"ERASE\"}", true, true, true);
    assert(!stored.mqtt_password[0]);
}

static void adc_diagnostics(void) {
    active = defaults();
    int rain[] = {4095, 4095, 4095, 4095, 4095, 4095, 4095, 4095, 4095};
    int soil[] = {2476, 2469, 2458, 2473, 2461, 2468, 2470, 2460, 2474};
    summarize_adc(&snapshot.rain, rain);
    summarize_adc(&snapshot.soil, soil);
    snapshot.tick_ms = now;
    snapshot.soil.mv = -1; // Raw diagnostics also work without voltage calibration.
    bool restart;
    cJSON *reply = request("{\"v\":1,\"id\":1,\"op\":\"status\"}", true, &restart);
    cJSON *data = cJSON_GetObjectItem(reply, "data");
    cJSON *stats = cJSON_GetObjectItem(data, "soil_adc");
    assert(cJSON_GetArraySize(stats) == 4);
    assert(cJSON_GetNumberValue(cJSON_GetObjectItem(stats, "min")) == 2458);
    assert(cJSON_GetNumberValue(cJSON_GetObjectItem(stats, "median")) == 2469);
    assert(cJSON_GetNumberValue(cJSON_GetObjectItem(stats, "max")) == 2476);
    assert(cJSON_GetNumberValue(cJSON_GetObjectItem(stats, "spread")) == 18);
    assert(!cJSON_HasObjectItem(data, "soil_mv"));
    stats = cJSON_GetObjectItem(data, "rain_adc");
    assert(cJSON_GetNumberValue(cJSON_GetObjectItem(stats, "median")) == 4095);
    assert(cJSON_GetNumberValue(cJSON_GetObjectItem(stats, "spread")) == 0);
    cJSON_Delete(reply);

    cJSON *env = channels(&active, &snapshot);
    assert(cJSON_GetArraySize(env) == 4);
    assert(cJSON_GetNumberValue(cJSON_GetObjectItem(env, "soil_raw")) == 2469);
    cJSON_Delete(env);
    cJSON *health = diagnostics(&snapshot);
    assert(!cJSON_HasObjectItem(health, "rain_adc") && !cJSON_HasObjectItem(health, "soil_adc"));
    cJSON_Delete(health);

    snapshot.soil.valid = false;
    reply = request("{\"v\":1,\"id\":2,\"op\":\"sensor_read\"}", false, &restart);
    data = cJSON_GetObjectItem(reply, "data");
    assert(!cJSON_HasObjectItem(data, "soil_adc") && cJSON_HasObjectItem(data, "rain_adc"));
    assert(cJSON_IsNull(cJSON_GetObjectItem(cJSON_GetObjectItem(data, "values"), "soil_raw")));
    cJSON_Delete(reply);
}

static void output(cJSON *j) {
    char *line = cJSON_PrintUnformatted(j);
    puts(line);
    cJSON_free(line);
    cJSON_Delete(j);
}

int main(void) {
    adc_diagnostics();
    configuration();
    frame_t frame = {0};
    for (int i = 0; i <= FRAME_MAX; i++)
        assert(!frame_push(&frame, 'a'));
    assert(frame_push(&frame, '\n') == -1);
    for (int i = 0; i < 2; i++) {
        assert(!frame_push(&frame, 'a') && !frame_push(&frame, 'b'));
        assert(frame_push(&frame, '\n') == 1 && !strcmp(frame.line, "ab"));
    }
    sample_t s = {0};
    backlog_t q = {0};
    offer(&q, &s, 2);
    assert(!q.count && !measurement(false, channels(&active, &s), now, 0, 1));
    s.utc_ms = 1797683691000LL;
    for (int i = 0; i < 3; i++) {
        s.tick_ms = i * 1000;
        offer(&q, &s, 2);
    }
    assert(q.count == 2 && q.drops == 1);
    expire(&q, 16000, 15);
    assert(q.count == 1 && q.expired == 1 && q.items[q.head].tick_ms == 2000);
    uint16_t pulses[42] = {30, 80};
    int bytes[] = {59, 0, 26, 0, 85};
    for (int i = 0; i < 40; i++)
        pulses[i + 2] = bytes[i / 8] & (128 >> (i % 8)) ? 70 : 27;
    assert(decode_dht(pulses, 42, &s) == DHT_OK && s.temperature == 26 && s.humidity == 59);
    pulses[41] = 26;
    assert(decode_dht(pulses, 42, &s) == DHT_CHECKSUM);
    assert(decode_dht(pulses, 28, &s) == DHT_TIMING);
    strcpy(active.node_id, "bench-b");
    s.dht_ok = true;
    s.rain = (analog_t){.valid = true, .raw = 2400};
    s.soil = (analog_t){.valid = true, .raw = 2265};
    output(measurement(false, channels(&active, &s), 128000, s.utc_ms, 1));
    output(control(NULL));
    output(control("connected"));
    output(control("connection_lost"));
    output(measurement(true, diagnostics(&s), 129000, s.utc_ms + 1000, 2));
    active.rain = active.soil = false;
    s.dht_ok = false;
    output(measurement(false, channels(&active, &s), 133000, s.utc_ms + 5000, 3));
    output(control(NULL));
    active.dht = false;
    assert(!measurement(false, channels(&active, &s), now, s.utc_ms, 4));
    return 0;
}
