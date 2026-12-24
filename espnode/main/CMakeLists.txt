idf_component_register(
    SRCS app_main.c protocol.c model.c config.c environment.c provision.c connectivity.c telemetry.c
    INCLUDE_DIRS "."
    PRIV_REQUIRES esp_wifi esp_netif esp_event nvs_flash mqtt mbedtls json esp_timer
        esp_adc esp_driver_gpio esp_driver_uart esp_driver_rmt esp_psram spi_flash esp_app_format
)
