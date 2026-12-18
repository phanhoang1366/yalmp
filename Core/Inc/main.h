/* USER CODE BEGIN Header */
/**
  ******************************************************************************
  * @file           : main.h
  * @brief          : Header for main.c file.
  *                   This file contains the common defines of the application.
  ******************************************************************************
  * @attention
  *
  * Copyright (c) 2026 STMicroelectronics.
  * All rights reserved.
  *
  * This software is licensed under terms that can be found in the LICENSE file
  * in the root directory of this software component.
  * If no LICENSE file comes with this software, it is provided AS-IS.
  *
  ******************************************************************************
  */
/* USER CODE END Header */

/* Define to prevent recursive inclusion -------------------------------------*/
#ifndef __MAIN_H
#define __MAIN_H

#ifdef __cplusplus
extern "C" {
#endif

/* Includes ------------------------------------------------------------------*/
#include "stm32f4xx_hal.h"

/* Private includes ----------------------------------------------------------*/
/* USER CODE BEGIN Includes */

/* USER CODE END Includes */

/* Exported types ------------------------------------------------------------*/
/* USER CODE BEGIN ET */
typedef struct {
    float x;
    float y;
    float z;
} ADXL345_Data_t;

typedef struct {
  float temperature;
  float humidity;
  uint8_t valid;
} DHT22_Data_t;

/* USER CODE END ET */

/* Exported constants --------------------------------------------------------*/
/* USER CODE BEGIN EC */

/* USER CODE END EC */

/* Exported macro ------------------------------------------------------------*/
/* USER CODE BEGIN EM */

/* USER CODE END EM */

/* Exported functions prototypes ---------------------------------------------*/
void Error_Handler(void);

/* USER CODE BEGIN EFP */
HAL_StatusTypeDef ADXL345_Init(void);
HAL_StatusTypeDef ADXL345_EnableDataReady(void);
HAL_StatusTypeDef ADXL345_ReadXYZ(ADXL345_Data_t *data);
HAL_StatusTypeDef DHT22_Read(DHT22_Data_t *data);
HAL_StatusTypeDef I2C1_RecoverPeripheral(void);
/* USER CODE END EFP */

/* Private defines -----------------------------------------------------------*/
#define STATUS_LED_Pin GPIO_PIN_13
#define STATUS_LED_GPIO_Port GPIOC
#define Raindrops_Pin GPIO_PIN_0
#define Raindrops_GPIO_Port GPIOA
#define Soil_Pin GPIO_PIN_1
#define Soil_GPIO_Port GPIOA
#define DHT22_Pin GPIO_PIN_12
#define DHT22_GPIO_Port GPIOB
#define ADXL345_INT1_Pin GPIO_PIN_14
#define ADXL345_INT1_GPIO_Port GPIOB
#define ADXL345_INT1_EXTI_IRQn EXTI15_10_IRQn

/* USER CODE BEGIN Private defines */
#define I2C1_SCL_Pin GPIO_PIN_6
#define I2C1_SDA_Pin GPIO_PIN_7
#define I2C1_Bus_GPIO_Port GPIOB

/* USER CODE END Private defines */

#ifdef __cplusplus
}
#endif

#endif /* __MAIN_H */
