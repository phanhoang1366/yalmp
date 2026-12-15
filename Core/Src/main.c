/* USER CODE BEGIN Header */
/**
  ******************************************************************************
  * @file           : main.c
  * @brief          : Main program body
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
/* Includes ------------------------------------------------------------------*/
#include "main.h"
#include "cmsis_os.h"
#include "adc.h"
#include "dma.h"
#include "i2c.h"
#include "tim.h"
#include "usart.h"
#include "gpio.h"

/* Private includes ----------------------------------------------------------*/
/* USER CODE BEGIN Includes */
#include <stdint.h>
#include <stdio.h>
#include <string.h>
/* USER CODE END Includes */

/* Private typedef -----------------------------------------------------------*/
/* USER CODE BEGIN PTD */

/* USER CODE END PTD */

/* Private define ------------------------------------------------------------*/
/* USER CODE BEGIN PD */
#define ADXL345_ADDR       (0x53U << 1)
#define ADXL345_DEVID      0x00
#define ADXL345_BW_RATE    0x2C
#define ADXL345_POWER_CTL  0x2D
#define ADXL345_DATA_FORMAT 0x31
#define ADXL345_DATAX0     0x32
#define ADXL345_EXPECTED_ID 0xE5U
#define ADXL345_MEASURE     0x08U

#define ADXL345_INT_ENABLE  0x2E
#define ADXL345_INT_MAP     0x2F
#define ADXL345_INT_SOURCE  0x30

#define ADXL345_INT_DATA_READY (1U << 7)
#define ADXL345_INT_ACTIVITY   (1U << 4)
#define ADXL345_INT_WATERMARK  (1U << 1)
/* USER CODE END PD */

/* Private macro -------------------------------------------------------------*/
/* USER CODE BEGIN PM */

/* USER CODE END PM */

/* Private variables ---------------------------------------------------------*/

/* USER CODE BEGIN PV */

/* USER CODE END PV */

/* Private function prototypes -----------------------------------------------*/
void SystemClock_Config(void);
void MX_FREERTOS_Init(void);
/* USER CODE BEGIN PFP */

/* USER CODE END PFP */

/* Private user code ---------------------------------------------------------*/
/* USER CODE BEGIN 0 */
static HAL_StatusTypeDef DHT22_WaitForLevel(GPIO_PinState level)
{
    /* TIM5 runs at 1 MHz in this project. Unsigned subtraction handles wrap. */
    uint32_t start = __HAL_TIM_GET_COUNTER(&htim5);
    while (HAL_GPIO_ReadPin(DHT22_GPIO_Port, DHT22_Pin) != level)
    {
        if ((__HAL_TIM_GET_COUNTER(&htim5) - start) >= 120U)
            return HAL_TIMEOUT;
    }
    return HAL_OK;
}

static HAL_StatusTypeDef DHT22_ReadFrame(uint8_t frame[5])
{
    /* The sensor acknowledges with a low pulse followed by a high pulse. */
    if (DHT22_WaitForLevel(GPIO_PIN_RESET) != HAL_OK ||
        DHT22_WaitForLevel(GPIO_PIN_SET) != HAL_OK ||
        DHT22_WaitForLevel(GPIO_PIN_RESET) != HAL_OK)
        return HAL_TIMEOUT;

    for (size_t bit = 0; bit < 40U; ++bit)
    {
        if (DHT22_WaitForLevel(GPIO_PIN_SET) != HAL_OK)
            return HAL_TIMEOUT;

        uint32_t high_start = __HAL_TIM_GET_COUNTER(&htim5);
        if (DHT22_WaitForLevel(GPIO_PIN_RESET) != HAL_OK)
            return HAL_TIMEOUT;

        /* The high pulse is about 26 us for a zero or 70 us for a one. */
        uint32_t high_us = __HAL_TIM_GET_COUNTER(&htim5) - high_start;
        frame[bit / 8U] = (uint8_t)((frame[bit / 8U] << 1) | (high_us >= 50U));
    }
    return HAL_OK;
}

HAL_StatusTypeDef DHT22_Read(DHT22_Data_t *data)
{
    data->valid = 0;
    uint8_t frame[5] = {0};

    /* PB12 is open drain. Writing high releases the pulled-up bus. */
    HAL_GPIO_WritePin(DHT22_GPIO_Port, DHT22_Pin, GPIO_PIN_RESET);
    if (osDelay(2) != osOK)
    {
        HAL_GPIO_WritePin(DHT22_GPIO_Port, DHT22_Pin, GPIO_PIN_SET);
        return HAL_ERROR;
    }

    /* Keep other tasks from interrupting pulse capture while leaving IRQs enabled. */
    int32_t lock = osKernelLock();
    HAL_GPIO_WritePin(DHT22_GPIO_Port, DHT22_Pin, GPIO_PIN_SET);
    if (lock < 0)
        return HAL_ERROR;

    HAL_StatusTypeDef status = DHT22_ReadFrame(frame);
    if (lock == 0)
        osKernelUnlock();

    if (status != HAL_OK)
        return status;

    if ((uint8_t)(frame[0] + frame[1] + frame[2] + frame[3]) != frame[4])
        return HAL_ERROR;

    uint16_t humidity = (uint16_t)((frame[0] << 8) | frame[1]);
    int16_t temperature = (int16_t)(((frame[2] & 0x7FU) << 8) | frame[3]);
    if ((frame[2] & 0x80U) != 0U)
        temperature = -temperature;

    data->humidity = humidity / 10.0f;
    data->temperature = temperature / 10.0f;
    data->valid = 1;
    return HAL_OK;
}

HAL_StatusTypeDef ADXL345_WriteReg(
    uint8_t reg, uint8_t value)
{
    return HAL_I2C_Mem_Write(
        &hi2c1, ADXL345_ADDR,
        reg, I2C_MEMADD_SIZE_8BIT,
        &value, 1, 10
    );
}

HAL_StatusTypeDef ADXL345_ReadRegs(
    uint8_t reg, uint8_t *data, uint16_t len)
{
    return HAL_I2C_Mem_Read(
        &hi2c1, ADXL345_ADDR,
        reg, I2C_MEMADD_SIZE_8BIT,
        data, len, 10
    );
}

static HAL_StatusTypeDef ADXL345_LogTransferFailure(
    const char *step, uint8_t reg, HAL_StatusTypeDef status)
{
    uint32_t error = status == HAL_BUSY ? HAL_I2C_ERROR_NONE : HAL_I2C_GetError(&hi2c1);
    char message[112];
    snprintf(message, sizeof(message),
             "[AXI] %s failed (reg 0x%02X, addr 0x%02X, HAL %d, I2C error 0x%02lX%s)\r\n",
             step, (unsigned int)reg, (unsigned int)(ADXL345_ADDR >> 1), (int)status,
             (unsigned long)error, (error & HAL_I2C_ERROR_AF) ? ", NACK" : "");
    HAL_UART_Transmit(&huart1, (const uint8_t *)message, strlen(message), 100);
    return status;
}

static HAL_StatusTypeDef ADXL345_LogMismatch(
    const char *reg_name, uint8_t expected, uint8_t actual)
{
    char message[80];
    snprintf(message, sizeof(message), "[AXI] %s mismatch (expected 0x%02X, got 0x%02X)\r\n",
             reg_name, (unsigned int)expected, (unsigned int)actual);
    HAL_UART_Transmit(&huart1, (const uint8_t *)message, strlen(message), 100);
    return HAL_ERROR;
}

HAL_StatusTypeDef ADXL345_Init(void)
{
    static const struct {
        uint8_t reg;
        uint8_t value;
        const char *step;
    } settings[] = {
        {ADXL345_POWER_CTL, 0x00, "enter standby"},
        {ADXL345_INT_ENABLE, 0x00, "disable interrupts during setup"},
        {ADXL345_DATA_FORMAT, 0x08, "set full resolution (+/-2 g)"},
        {ADXL345_BW_RATE, 0x0A, "set output rate (100 Hz)"},
        {ADXL345_POWER_CTL, ADXL345_MEASURE, "enable measurement"},
    };

    uint8_t id;
    HAL_StatusTypeDef status = ADXL345_ReadRegs(ADXL345_DEVID, &id, 1);
    if (status != HAL_OK)
        return ADXL345_LogTransferFailure("read DEVID", ADXL345_DEVID, status);

    if (id != ADXL345_EXPECTED_ID)
        return ADXL345_LogMismatch("DEVID", ADXL345_EXPECTED_ID, id);

    for (size_t i = 0; i < sizeof(settings) / sizeof(settings[0]); ++i)
    {
        status = ADXL345_WriteReg(settings[i].reg, settings[i].value);
        if (status != HAL_OK)
            return ADXL345_LogTransferFailure(settings[i].step, settings[i].reg, status);
    }

    uint8_t power_ctl;
    status = ADXL345_ReadRegs(ADXL345_POWER_CTL, &power_ctl, 1);
    if (status != HAL_OK)
        return ADXL345_LogTransferFailure("read back POWER_CTL", ADXL345_POWER_CTL, status);

    if (power_ctl != ADXL345_MEASURE)
        return ADXL345_LogMismatch("POWER_CTL", ADXL345_MEASURE, power_ctl);

    return HAL_OK;
}

HAL_StatusTypeDef ADXL345_EnableDataReady(void)
{
    HAL_StatusTypeDef status = ADXL345_WriteReg(ADXL345_INT_MAP, 0x00);
    if (status != HAL_OK)
        return ADXL345_LogTransferFailure("map DATA_READY to INT1", ADXL345_INT_MAP, status);

    return ADXL345_WriteReg(ADXL345_INT_ENABLE, ADXL345_INT_DATA_READY);
}

HAL_StatusTypeDef ADXL345_ReadXYZ(
    ADXL345_Data_t *data)
{
    uint8_t buf[6];

    HAL_StatusTypeDef status =
        ADXL345_ReadRegs(ADXL345_DATAX0, buf, 6);

    if (status != HAL_OK)
        return status;

    int16_t x = (int16_t)(
        ((uint16_t)buf[1] << 8) | buf[0]);

    int16_t y = (int16_t)(
        ((uint16_t)buf[3] << 8) | buf[2]);

    int16_t z = (int16_t)(
        ((uint16_t)buf[5] << 8) | buf[4]);

    data->x = x * 0.0039f;
    data->y = y * 0.0039f;
    data->z = z * 0.0039f;

    return HAL_OK;
}

static void I2C1_BusClearDelay(void)
{
    uint32_t start = __HAL_TIM_GET_COUNTER(&htim5);
    while ((__HAL_TIM_GET_COUNTER(&htim5) - start) < 5U)
    {
    }
}

static HAL_StatusTypeDef I2C1_ReleaseClock(void)
{
    HAL_GPIO_WritePin(I2C1_Bus_GPIO_Port, I2C1_SCL_Pin, GPIO_PIN_SET);
    uint32_t start = __HAL_TIM_GET_COUNTER(&htim5);
    while (HAL_GPIO_ReadPin(I2C1_Bus_GPIO_Port, I2C1_SCL_Pin) == GPIO_PIN_RESET)
    {
        if ((__HAL_TIM_GET_COUNTER(&htim5) - start) >= 1000U)
            return HAL_TIMEOUT;
    }
    I2C1_BusClearDelay();
    return HAL_OK;
}

static HAL_StatusTypeDef I2C1_ClearBus(void)
{
    if (I2C1_ReleaseClock() != HAL_OK)
        return HAL_TIMEOUT;

    if (HAL_GPIO_ReadPin(I2C1_Bus_GPIO_Port, I2C1_SDA_Pin) == GPIO_PIN_SET)
        return HAL_OK;

    for (unsigned int pulse = 0; pulse < 9U; ++pulse)
    {
        HAL_GPIO_WritePin(I2C1_Bus_GPIO_Port, I2C1_SCL_Pin, GPIO_PIN_RESET);
        I2C1_BusClearDelay();
        if (I2C1_ReleaseClock() != HAL_OK)
            return HAL_TIMEOUT;

        if (HAL_GPIO_ReadPin(I2C1_Bus_GPIO_Port, I2C1_SDA_Pin) == GPIO_PIN_SET)
        {
            /* Generate STOP by releasing SDA while SCL is high. */
            HAL_GPIO_WritePin(I2C1_Bus_GPIO_Port, I2C1_SCL_Pin, GPIO_PIN_RESET);
            HAL_GPIO_WritePin(I2C1_Bus_GPIO_Port, I2C1_SDA_Pin, GPIO_PIN_RESET);
            I2C1_BusClearDelay();
            if (I2C1_ReleaseClock() != HAL_OK)
                return HAL_TIMEOUT;

            HAL_GPIO_WritePin(I2C1_Bus_GPIO_Port, I2C1_SDA_Pin, GPIO_PIN_SET);
            I2C1_BusClearDelay();
            return HAL_GPIO_ReadPin(I2C1_Bus_GPIO_Port, I2C1_SDA_Pin) == GPIO_PIN_SET
                ? HAL_OK : HAL_BUSY;
        }
    }
    return HAL_BUSY;
}

HAL_StatusTypeDef I2C1_RecoverPeripheral(void)
{
    HAL_StatusTypeDef status = HAL_I2C_DeInit(&hi2c1);
    if (status != HAL_OK)
        return status;

    GPIO_InitTypeDef pins = {0};
    pins.Pin = I2C1_SCL_Pin | I2C1_SDA_Pin;
    pins.Mode = GPIO_MODE_OUTPUT_OD;
    pins.Pull = GPIO_NOPULL;
    pins.Speed = GPIO_SPEED_FREQ_LOW;
    HAL_GPIO_WritePin(I2C1_Bus_GPIO_Port, pins.Pin, GPIO_PIN_SET);
    HAL_GPIO_Init(I2C1_Bus_GPIO_Port, &pins);

    status = I2C1_ClearBus();
    HAL_GPIO_WritePin(I2C1_Bus_GPIO_Port, pins.Pin, GPIO_PIN_SET);

    __HAL_RCC_I2C1_FORCE_RESET();
    __DSB();
    __HAL_RCC_I2C1_RELEASE_RESET();

    /* HAL restores the alternate-function pins even if bus clearing failed. */
    HAL_StatusTypeDef init_status = HAL_I2C_Init(&hi2c1);
    return init_status != HAL_OK ? init_status : status;
}
/* USER CODE END 0 */

/**
  * @brief  The application entry point.
  * @retval int
  */
int main(void)
{

  /* USER CODE BEGIN 1 */

  /* USER CODE END 1 */

  /* MCU Configuration--------------------------------------------------------*/

  /* Reset of all peripherals, Initializes the Flash interface and the Systick. */
  HAL_Init();

  /* USER CODE BEGIN Init */

  /* USER CODE END Init */

  /* Configure the system clock */
  SystemClock_Config();

  /* USER CODE BEGIN SysInit */

  /* USER CODE END SysInit */

  /* Initialize all configured peripherals */
  MX_GPIO_Init();
  MX_DMA_Init();
  MX_USART1_UART_Init();
  MX_USART2_UART_Init();
  MX_ADC1_Init();
  MX_TIM5_Init();
  MX_USART6_UART_Init();
  MX_I2C1_Init();
  /* USER CODE BEGIN 2 */
  HAL_TIM_Base_Start(&htim5);
  /* USER CODE END 2 */

  /* Init scheduler */
  osKernelInitialize();  /* Call init function for freertos objects (in cmsis_os2.c) */
  MX_FREERTOS_Init();

  /* Start scheduler */
  osKernelStart();

  /* We should never get here as control is now taken by the scheduler */

  /* Infinite loop */
  /* USER CODE BEGIN WHILE */
  while (1)
  {
    /* USER CODE END WHILE */

    /* USER CODE BEGIN 3 */
  }
  /* USER CODE END 3 */
}

/**
  * @brief System Clock Configuration
  * @retval None
  */
void SystemClock_Config(void)
{
  RCC_OscInitTypeDef RCC_OscInitStruct = {0};
  RCC_ClkInitTypeDef RCC_ClkInitStruct = {0};

  /** Configure the main internal regulator output voltage
  */
  __HAL_RCC_PWR_CLK_ENABLE();
  __HAL_PWR_VOLTAGESCALING_CONFIG(PWR_REGULATOR_VOLTAGE_SCALE1);

  /** Initializes the RCC Oscillators according to the specified parameters
  * in the RCC_OscInitTypeDef structure.
  */
  RCC_OscInitStruct.OscillatorType = RCC_OSCILLATORTYPE_HSE;
  RCC_OscInitStruct.HSEState = RCC_HSE_ON;
  RCC_OscInitStruct.PLL.PLLState = RCC_PLL_ON;
  RCC_OscInitStruct.PLL.PLLSource = RCC_PLLSOURCE_HSE;
  RCC_OscInitStruct.PLL.PLLM = 25;
  RCC_OscInitStruct.PLL.PLLN = 200;
  RCC_OscInitStruct.PLL.PLLP = RCC_PLLP_DIV2;
  RCC_OscInitStruct.PLL.PLLQ = 4;
  if (HAL_RCC_OscConfig(&RCC_OscInitStruct) != HAL_OK)
  {
    Error_Handler();
  }

  /** Initializes the CPU, AHB and APB buses clocks
  */
  RCC_ClkInitStruct.ClockType = RCC_CLOCKTYPE_HCLK|RCC_CLOCKTYPE_SYSCLK
                              |RCC_CLOCKTYPE_PCLK1|RCC_CLOCKTYPE_PCLK2;
  RCC_ClkInitStruct.SYSCLKSource = RCC_SYSCLKSOURCE_PLLCLK;
  RCC_ClkInitStruct.AHBCLKDivider = RCC_SYSCLK_DIV1;
  RCC_ClkInitStruct.APB1CLKDivider = RCC_HCLK_DIV2;
  RCC_ClkInitStruct.APB2CLKDivider = RCC_HCLK_DIV1;

  if (HAL_RCC_ClockConfig(&RCC_ClkInitStruct, FLASH_LATENCY_3) != HAL_OK)
  {
    Error_Handler();
  }
}

/* USER CODE BEGIN 4 */

/* USER CODE END 4 */

/**
  * @brief  Period elapsed callback in non blocking mode
  * @note   This function is called  when TIM11 interrupt took place, inside
  * HAL_TIM_IRQHandler(). It makes a direct call to HAL_IncTick() to increment
  * a global variable "uwTick" used as application time base.
  * @param  htim : TIM handle
  * @retval None
  */
void HAL_TIM_PeriodElapsedCallback(TIM_HandleTypeDef *htim)
{
  /* USER CODE BEGIN Callback 0 */

  /* USER CODE END Callback 0 */
  if (htim->Instance == TIM11)
  {
    HAL_IncTick();
  }
  /* USER CODE BEGIN Callback 1 */

  /* USER CODE END Callback 1 */
}

/**
  * @brief  This function is executed in case of error occurrence.
  * @retval None
  */
void Error_Handler(void)
{
  /* USER CODE BEGIN Error_Handler_Debug */
  /* User can add his own implementation to report the HAL error return state */
  __disable_irq();
  while (1)
  {
  }
  /* USER CODE END Error_Handler_Debug */
}
#ifdef USE_FULL_ASSERT
/**
  * @brief  Reports the name of the source file and the source line number
  *         where the assert_param error has occurred.
  * @param  file: pointer to the source file name
  * @param  line: assert_param error line source number
  * @retval None
  */
void assert_failed(uint8_t *file, uint32_t line)
{
  /* USER CODE BEGIN 6 */
  /* User can add his own implementation to report the file name and line number,
     ex: printf("Wrong parameters value: file %s on line %d\r\n", file, line) */
  /* USER CODE END 6 */
}
#endif /* USE_FULL_ASSERT */
