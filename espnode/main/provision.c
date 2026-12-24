#include "node.h"
#include "driver/gpio.h"
#include "driver/uart.h"
#include "esp_psram.h"
#include "esp_app_desc.h"
#include "esp_system.h"
#include <string.h>

cJSON *device_info(void) {
    cJSON *j = cJSON_CreateObject();
    cJSON_AddStringToObject(j, "chip", "ESP32-S3");
    cJSON_AddStringToObject(j, "device_id", device_id);
    cJSON_AddStringToObject(j, "node_id", active.node_id);
    cJSON_AddStringToObject(j, "firmware", esp_app_get_description()->version);
    cJSON_AddNumberToObject(j, "flash", flash_bytes);
    cJSON_AddNumberToObject(j, "psram", esp_psram_get_size());
    cJSON_AddBoolToObject(j, "configured", configured);
    return j;
}

static void emit(cJSON *reply) {
    char *line = cJSON_PrintUnformatted(reply);
    if (line) {
        uart_write_bytes(UART_NUM_0, "SW1<", 4);
        uart_write_bytes(UART_NUM_0, line, strlen(line));
        uart_write_bytes(UART_NUM_0, "\n", 1);
        cJSON_free(line);
    }
    cJSON_Delete(reply);
}

void provision(void) {
    ESP_ERROR_CHECK(uart_driver_install(UART_NUM_0, 4096, 0, 0, NULL, 0));
    gpio_config_t boot = {
        .pin_bit_mask = 1ULL << GPIO_NUM_0, .mode = GPIO_MODE_INPUT, .pull_up_en = true};
    ESP_ERROR_CHECK(gpio_config(&boot));
    static frame_t frame;
    int64_t pressed = 0, unlock_until = 0, last_byte = 0;
    bool released = false;
    for (;;) {
        int64_t now = uptime_ms();
        if (gpio_get_level(GPIO_NUM_0)) {
            pressed = 0;
            released = true;
        } else if (released) {
            if (!pressed)
                pressed = now;
            if (now - pressed >= 3000) {
                unlock_until = now + 300000;
                released = false;
                discard_stage();
            }
        }
        bool unlocked = !configured || now < unlock_until;
        if (!unlocked)
            discard_stage();
        expire_stage();
        if (frame.used && now - last_byte > 2000)
            memset(&frame, 0, sizeof frame);
        char bytes[128];
        int n = uart_read_bytes(UART_NUM_0, bytes, sizeof bytes, pdMS_TO_TICKS(50));
        if (n > 0)
            last_byte = now;
        for (int i = 0; i < n; i++) {
            int result = frame_push(&frame, bytes[i]);
            if (!result)
                continue;
            bool restart = false;
            if (result < 0)
                emit(request("", unlocked, &restart));
            else if (!strncmp(frame.line, "SW1>", 4))
                emit(request(frame.line + 4, unlocked, &restart));
            memset(frame.line, 0, sizeof frame.line);
            if (restart) {
                uart_wait_tx_done(UART_NUM_0, pdMS_TO_TICKS(500));
                prepare_restart();
                vTaskDelay(pdMS_TO_TICKS(150));
                esp_restart();
            }
        }
    }
}
