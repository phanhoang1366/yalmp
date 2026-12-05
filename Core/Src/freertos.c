/* USER CODE BEGIN Header */
/**
  ******************************************************************************
  * File Name          : freertos.c
  * Description        : Code for freertos applications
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
#include "FreeRTOS.h"
#include "task.h"
#include "main.h"
#include "cmsis_os.h"

/* Private includes ----------------------------------------------------------*/
/* USER CODE BEGIN Includes */
#include "adc.h"
#include "usart.h"
#include <stdio.h>
#include <string.h>
/* USER CODE END Includes */

/* Private typedef -----------------------------------------------------------*/
/* USER CODE BEGIN PTD */

/* USER CODE END PTD */

/* Private define ------------------------------------------------------------*/
/* USER CODE BEGIN PD */

/* USER CODE END PD */

/* Private macro -------------------------------------------------------------*/
/* USER CODE BEGIN PM */

/* USER CODE END PM */

/* Private variables ---------------------------------------------------------*/
/* USER CODE BEGIN Variables */
ADXL345_Data_t acc;
static uint32_t rainAdc;
static DHT22_Data_t dht22;
/* USER CODE END Variables */
/* Definitions for statusTask */
osThreadId_t statusTaskHandle;
const osThreadAttr_t statusTask_attributes = {
  .name = "statusTask",
  .stack_size = 128 * 4,
  .priority = (osPriority_t) osPriorityLow,
};
/* Definitions for motionTask */
osThreadId_t motionTaskHandle;
const osThreadAttr_t motionTask_attributes = {
  .name = "motionTask",
  .stack_size = 256 * 4,
  .priority = (osPriority_t) osPriorityHigh,
};
/* Definitions for environmentTask */
osThreadId_t environmentTaskHandle;
const osThreadAttr_t environmentTask_attributes = {
  .name = "environmentTask",
  .stack_size = 256 * 4,
  .priority = (osPriority_t) osPriorityNormal,
};
/* Definitions for gpsTask */
osThreadId_t gpsTaskHandle;
const osThreadAttr_t gpsTask_attributes = {
  .name = "gpsTask",
  .stack_size = 384 * 4,
  .priority = (osPriority_t) osPriorityNormal,
};
/* Definitions for telemetryTask */
osThreadId_t telemetryTaskHandle;
const osThreadAttr_t telemetryTask_attributes = {
  .name = "telemetryTask",
  .stack_size = 512 * 4,
  .priority = (osPriority_t) osPriorityBelowNormal,
};
/* Definitions for sensorMutex */
osMutexId_t sensorMutexHandle;
const osMutexAttr_t sensorMutex_attributes = {
  .name = "sensorMutex"
};

/* Private function prototypes -----------------------------------------------*/
/* USER CODE BEGIN FunctionPrototypes */
static HAL_StatusTypeDef ReadRainAdc(uint32_t *value);
static void LogEnvironment(HAL_StatusTypeDef rainStatus, HAL_StatusTypeDef dhtStatus);
/* USER CODE END FunctionPrototypes */

void StartDefaultTask(void *argument);
void StartTask02(void *argument);
void StartTask03(void *argument);
void StartTask04(void *argument);
void StartTask05(void *argument);

void MX_FREERTOS_Init(void); /* (MISRA C 2004 rule 8.1) */

/* Hook prototypes */
void vApplicationStackOverflowHook(xTaskHandle xTask, signed char *pcTaskName);
void vApplicationMallocFailedHook(void);

/* USER CODE BEGIN 4 */
void vApplicationStackOverflowHook(xTaskHandle xTask, signed char *pcTaskName)
{
   /* Run time stack overflow checking is performed if
   configCHECK_FOR_STACK_OVERFLOW is defined to 1 or 2. This hook function is
   called if a stack overflow is detected. */
}
/* USER CODE END 4 */

/* USER CODE BEGIN 5 */
void vApplicationMallocFailedHook(void)
{
   /* vApplicationMallocFailedHook() will only be called if
   configUSE_MALLOC_FAILED_HOOK is set to 1 in FreeRTOSConfig.h. It is a hook
   function that will get called if a call to pvPortMalloc() fails.
   pvPortMalloc() is called internally by the kernel whenever a task, queue,
   timer or semaphore is created. It is also called by various parts of the
   demo application. If heap_1.c or heap_2.c are used, then the size of the
   heap available to pvPortMalloc() is defined by configTOTAL_HEAP_SIZE in
   FreeRTOSConfig.h, and the xPortGetFreeHeapSize() API function can be used
   to query the size of free heap space that remains (although it does not
   provide information on how the remaining heap might be fragmented). */
}
/* USER CODE END 5 */

/**
  * @brief  FreeRTOS initialization
  * @param  None
  * @retval None
  */
void MX_FREERTOS_Init(void) {
  /* USER CODE BEGIN Init */

  /* USER CODE END Init */
  /* Create the mutex(es) */
  /* creation of sensorMutex */
  sensorMutexHandle = osMutexNew(&sensorMutex_attributes);

  /* USER CODE BEGIN RTOS_MUTEX */
  /* add mutexes, ... */
  /* USER CODE END RTOS_MUTEX */

  /* USER CODE BEGIN RTOS_SEMAPHORES */
  /* add semaphores, ... */
  /* USER CODE END RTOS_SEMAPHORES */

  /* USER CODE BEGIN RTOS_TIMERS */
  /* start timers, add new ones, ... */
  /* USER CODE END RTOS_TIMERS */

  /* USER CODE BEGIN RTOS_QUEUES */
  /* add queues, ... */
  /* USER CODE END RTOS_QUEUES */

  /* Create the thread(s) */
  /* creation of statusTask */
  statusTaskHandle = osThreadNew(StartDefaultTask, NULL, &statusTask_attributes);

  /* creation of motionTask */
  motionTaskHandle = osThreadNew(StartTask02, NULL, &motionTask_attributes);

  /* creation of environmentTask */
  environmentTaskHandle = osThreadNew(StartTask03, NULL, &environmentTask_attributes);

  /* creation of gpsTask */
  gpsTaskHandle = osThreadNew(StartTask04, NULL, &gpsTask_attributes);

  /* creation of telemetryTask */
  telemetryTaskHandle = osThreadNew(StartTask05, NULL, &telemetryTask_attributes);

  /* USER CODE BEGIN RTOS_THREADS */
  /* add threads, ... */
  /* USER CODE END RTOS_THREADS */

  /* USER CODE BEGIN RTOS_EVENTS */
  /* add events, ... */
  /* USER CODE END RTOS_EVENTS */

}

/* USER CODE BEGIN Header_StartDefaultTask */
/**
  * @brief  Function implementing the statusTask thread.
  * @param  argument: Not used
  * @retval None
  */
/* USER CODE END Header_StartDefaultTask */
void StartDefaultTask(void *argument)
{
  /* USER CODE BEGIN StartDefaultTask */
    for (;;)
    {
        HAL_GPIO_TogglePin(
            STATUS_LED_GPIO_Port,
            STATUS_LED_Pin
        );

        osDelay(500);
    }
  /* USER CODE END StartDefaultTask */
}

/* USER CODE BEGIN Header_StartTask02 */
/**
* @brief Function implementing the motionTask thread.
* @param argument: Not used
* @retval None
*/
/* USER CODE END Header_StartTask02 */
void StartTask02(void *argument)
{
  /* USER CODE BEGIN StartTask02 */
  char buf[96];
  HAL_StatusTypeDef status;

  while ((status = ADXL345_Init()) != HAL_OK)
  {
    snprintf(buf, sizeof(buf), "[AXI] init failed (status %d)\r\n",
             (int)status);
    HAL_UART_Transmit(&huart1, (uint8_t *)buf, strlen(buf), 100);
    osDelay(2000);
  }
  osDelay(20);  // Allow the first sample after enabling measurement.

  for (;;)
  {
    status = ADXL345_ReadXYZ(&acc);
    if (status == HAL_OK)
    {
      snprintf(buf, sizeof(buf), "[AXI] X: %ld Y: %ld Z: %ld mg\r\n",
               (long)(acc.x * 1000.0f), (long)(acc.y * 1000.0f), (long)(acc.z * 1000.0f));
    }
    else
    {
      snprintf(buf, sizeof(buf), "[AXI] read failed (status %d)\r\n", (int)status);
    }
    HAL_UART_Transmit(&huart1, (uint8_t *)buf, strlen(buf), 100);
    osDelay(2000);
  }
  /* USER CODE END StartTask02 */
}

/* USER CODE BEGIN Header_StartTask03 */
/**
* @brief Function implementing the environmentTask thread.
* @param argument: Not used
* @retval None
*/
/* USER CODE END Header_StartTask03 */
void StartTask03(void *argument)
{
  /* USER CODE BEGIN StartTask03 */
  const uint32_t rainPeriod = pdMS_TO_TICKS(100);
  const uint32_t dhtPeriod = pdMS_TO_TICKS(5000);
  uint32_t rainTick = osKernelGetTickCount();
  uint32_t lastDhtTick = rainTick;

  for (;;)
  {
    HAL_StatusTypeDef rainStatus = ReadRainAdc(&rainAdc);

    uint32_t now = osKernelGetTickCount();
    if ((now - lastDhtTick) >= dhtPeriod)
    {
      lastDhtTick = now;
      HAL_StatusTypeDef dhtStatus = DHT22_Read(&dht22);
      LogEnvironment(rainStatus, dhtStatus);
    }

    rainTick += rainPeriod;
    if (osDelayUntil(rainTick) != osOK)
      rainTick = osKernelGetTickCount();
  }
  /* USER CODE END StartTask03 */
}

/* USER CODE BEGIN Header_StartTask04 */
/**
* @brief Function implementing the gpsTask thread.
* @param argument: Not used
* @retval None
*/
/* USER CODE END Header_StartTask04 */
void StartTask04(void *argument)
{
  /* USER CODE BEGIN StartTask04 */
  /* Infinite loop */
  for(;;)
  {
    osDelay(1);
  }
  /* USER CODE END StartTask04 */
}

/* USER CODE BEGIN Header_StartTask05 */
/**
* @brief Function implementing the telemetryTask thread.
* @param argument: Not used
* @retval None
*/
/* USER CODE END Header_StartTask05 */
void StartTask05(void *argument)
{
  /* USER CODE BEGIN StartTask05 */
    static const char message[] =
        ".\r\n";

    for (;;)
    {
        HAL_UART_Transmit(
            &huart1,
            (uint8_t *)message,
            sizeof(message) - 1,
            100
        );

        osDelay(1000);
    }
  /* USER CODE END StartTask05 */
}

/* Private application code --------------------------------------------------*/
/* USER CODE BEGIN Application */
static HAL_StatusTypeDef ReadRainAdc(uint32_t *value)
{
  HAL_StatusTypeDef status = HAL_ADC_Start(&hadc1);
  if (status != HAL_OK)
    return status;

  status = HAL_ADC_PollForConversion(&hadc1, 5);
  if (status == HAL_OK)
    *value = HAL_ADC_GetValue(&hadc1);

  HAL_StatusTypeDef stopStatus = HAL_ADC_Stop(&hadc1);
  return status == HAL_OK ? stopStatus : status;
}

static void LogEnvironment(HAL_StatusTypeDef rainStatus, HAL_StatusTypeDef dhtStatus)
{
  char buf[96];
  if (rainStatus == HAL_OK)
    snprintf(buf, sizeof(buf), "[ENV] Rain ADC %lu", (unsigned long)rainAdc);
  else
    snprintf(buf, sizeof(buf), "[ENV] Rain ADC failed (HAL %d)", (int)rainStatus);

  size_t used = strlen(buf);
  if (dhtStatus == HAL_OK)
  {
    float tempTenths = dht22.temperature * 10.0f;
    long temperature = (long)((tempTenths < 0.0f ? -tempTenths : tempTenths) + 0.5f);
    unsigned long humidity = (unsigned long)(dht22.humidity * 10.0f + 0.5f);
    snprintf(&buf[used], sizeof(buf) - used, " | %s%ld.%ld C, %lu.%lu %%RH\r\n",
             tempTenths < 0.0f ? "-" : "", temperature / 10, temperature % 10,
             humidity / 10, humidity % 10);
  }
  else
  {
    snprintf(&buf[used], sizeof(buf) - used, " | DHT22 failed (HAL %d)\r\n", (int)dhtStatus);
  }
  HAL_UART_Transmit(&huart1, (const uint8_t *)buf, strlen(buf), 100);
}

/* USER CODE END Application */

