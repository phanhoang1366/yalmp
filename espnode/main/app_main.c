#include "node.h"
#include "nvs_flash.h"
#include "esp_flash.h"
#include "esp_mac.h"
#include "esp_random.h"
#include "esp_timer.h"
#include "esp_psram.h"
#include "esp_log.h"
#include <string.h>
#include <stdio.h>

settings_t active;
bool configured;
char device_id[13], session_id[33];
uint32_t flash_bytes;

int64_t uptime_ms(void) { return esp_timer_get_time() / 1000; }

bool load_settings(settings_t *out) {
    nvs_handle_t h;
    settings_t stored;
    size_t n = sizeof stored;
    if (nvs_open("slope", NVS_READONLY, &h) != ESP_OK)
        return false;
    esp_err_t rc = nvs_get_blob(h, "config", &stored, &n);
    nvs_close(h);
    if (rc != ESP_OK || n != sizeof stored || !valid_settings(&stored))
        return false;
    *out = stored;
    return true;
}

bool persist(const settings_t *s) {
    if (s && !valid_settings(s))
        return false;
    nvs_handle_t h;
    if (nvs_open("slope", NVS_READWRITE, &h) != ESP_OK)
        return false;
    esp_err_t rc = s ? nvs_set_blob(h, "config", s, sizeof *s) : nvs_erase_key(h, "config");
    if (!s && rc == ESP_ERR_NVS_NOT_FOUND)
        rc = ESP_OK;
    if (rc == ESP_OK)
        rc = nvs_commit(h);
    nvs_close(h);
    return rc == ESP_OK;
}

void app_main(void) {
    // Keep IDF connection logs (including network names) off the provisioning wire.
    esp_log_level_set("*", ESP_LOG_NONE);
    uint8_t mac[6], random[16];
    ESP_ERROR_CHECK(esp_read_mac(mac, ESP_MAC_WIFI_STA));
    esp_fill_random(random, sizeof random);
    for (int i = 0; i < 6; i++)
        sprintf(device_id + 2 * i, "%02x", mac[i]);
    for (int i = 0; i < 16; i++)
        sprintf(session_id + 2 * i, "%02x", random[i]);
    esp_flash_get_physical_size(NULL, &flash_bytes);
    active = defaults();
    configured = nvs_flash_init() == ESP_OK && load_settings(&active);
    printf("SlopeWatch ESP32-S3 flash=%lu psram=%u configured=%d\n", (unsigned long)flash_bytes,
           (unsigned)esp_psram_get_size(), configured);
    start_sensors();
    if (configured)
        start_network();
    provision();
}
