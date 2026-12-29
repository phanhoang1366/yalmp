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
#include "i2c.h"
#include "sensor_store.h"
#include "runtime_fault.h"
#include "ssp.h"
#include "usart.h"
#include <stdbool.h>
#include <stdio.h>
#include <string.h>
#include <math.h>
/* USER CODE END Includes */

/* Private typedef -----------------------------------------------------------*/
/* USER CODE BEGIN PTD */

/* USER CODE END PTD */

/* Private define ------------------------------------------------------------*/
/* USER CODE BEGIN PD */
#define MOTION_DATA_READY (1U << 0)

#define MOTION_WAIT_TICKS pdMS_TO_TICKS(100)
#define MOTION_RETRY_TICKS pdMS_TO_TICKS(250)
#define MAX_I2C_FAILURES  3U
#define MAX_MISSING_INTERRUPTS 3U

#define MOTION_WINDOW    100U
/* 100 Hz, timed at XYZ read completion. Check across window boundaries too. */
#define MOTION_MIN_STEP_MS 4U
#define MOTION_MAX_STEP_MS 16U
#define MOTION_MIN_SPAN_MS 940U
#define MOTION_MAX_SPAN_MS 1040U
#define FILTER_ALPHA     0.03093f

#define IMPACT_THRESHOLD 0.10f

#define VIB_RMS_ON       0.025f
#define VIB_RMS_OFF      0.012f

#define VIB_ON_WINDOWS   3U
#define VIB_OFF_WINDOWS  5U

#define TELEMETRY_PERIOD_TICKS pdMS_TO_TICKS(1000)
#define TELEMETRY_SLOW_TICKS   pdMS_TO_TICKS(5000)
#define MOTION_MAX_AGE_MS      2500U
#define ENV_MAX_AGE_MS         12000U

#define ENV_ADC_DONE    (1U << 0)
#define ENV_ADC_ERROR   (1U << 1)
#define ENV_ADC_FLAGS   (ENV_ADC_DONE | ENV_ADC_ERROR)
/* USER CODE END PD */

/* Private macro -------------------------------------------------------------*/
/* USER CODE BEGIN PM */

/* USER CODE END PM */

/* Private variables ---------------------------------------------------------*/
/* USER CODE BEGIN Variables */
ADXL345_Data_t acc;
/* ADC1 DMA writes one halfword per rank, in rain then soil order. */
_Alignas(uint32_t) static volatile uint16_t environmentAdc[2];
static DHT22_Data_t dht22;

static float gx, gy, gz;
static float sum_sq;
static float peak_sq;
static uint32_t sample_count;
static uint8_t initialized = 0;
static uint32_t windowStart, lastSample, windowGap;
static bool haveSample;
static uint8_t invalidFlags;
static volatile struct {
    uint32_t valid, interruptions, timeouts, readErrors, configureAttempts;
    uint32_t timingErrors, maxGapMs, lastSpanMs, lastGapMs, discardedSamples;
} motionStats;

static uint8_t vibration_active;
static uint32_t vibration_events;

static uint32_t vib_above_count = 0;
static uint32_t vib_below_count = 0;
static uint32_t impact_events = 0;

static volatile struct {
    RuntimeFault reason;
    uintptr_t detail;
    uint32_t allocationFailures;
    uint8_t missingStatus, missingGps;
} runtimeFault;
static volatile bool creatingThreads;
static volatile bool creatingMutex;

#if SLOPE_STACK_DIAGNOSTICS
static volatile struct {
    uint32_t heapFree, heapMinimum;
    uint32_t status, motion, environment, gps, telemetry;
} stackMargins;
#endif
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
  .stack_size = 512 * 4,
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
static HAL_StatusTypeDef ReadEnvironmentAdc(void);
static void LogEnvironment(const EnvironmentSnapshot_t *snapshot,
                           HAL_StatusTypeDef adcStatus, HAL_StatusTypeDef dhtStatus);
static HAL_StatusTypeDef Motion_Configure(void);
static void Motion_LogFault(const char *step, HAL_StatusTypeDef status);
static void Motion_Process(const ADXL345_Data_t *a);
static void Motion_Interrupt(uint8_t fault);
static void Vibration_Detect(float rms);
static bool SendTelemetryFrame(const char *frame, int length);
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
void Runtime_Fatal(RuntimeFault reason, uintptr_t detail)
{
    __disable_irq();
    runtimeFault.detail = detail;
    runtimeFault.reason = reason;
    for (;;) { __NOP(); }
}

void vApplicationStackOverflowHook(xTaskHandle xTask, signed char *pcTaskName)
{
    (void)pcTaskName;
    Runtime_Fatal(FAULT_STACK, (uintptr_t)xTask);
}
/* USER CODE END 4 */

/* USER CODE BEGIN 5 */
void vApplicationMallocFailedHook(void)
{
    runtimeFault.allocationFailures++;
    /* heap_4 calls here before osThreadNew can return NULL. Only defer
       inside the generated pre-scheduler block checked in RTOS_THREADS. */
    if (!creatingThreads)
        Runtime_Fatal(creatingMutex ? FAULT_SENSOR_MUTEX : FAULT_MALLOC, 0);
}
/* USER CODE END 5 */

/**
  * @brief  FreeRTOS initialization
  * @param  None
  * @retval None
  */
void MX_FREERTOS_Init(void) {
  /* USER CODE BEGIN Init */
  if (osKernelGetState() != osKernelReady)
    Runtime_Fatal(FAULT_KERNEL_INIT, 0);
  creatingMutex = true;
  /* USER CODE END Init */
  /* Create the mutex(es) */
  /* creation of sensorMutex */
  sensorMutexHandle = osMutexNew(&sensorMutex_attributes);

  /* USER CODE BEGIN RTOS_MUTEX */
  creatingMutex = false;
  if (sensorMutexHandle == NULL)
    Runtime_Fatal(FAULT_SENSOR_MUTEX, 0);
  /* USER CODE END RTOS_MUTEX */

  /* USER CODE BEGIN RTOS_SEMAPHORES */
  /* add semaphores, ... */
  /* USER CODE END RTOS_SEMAPHORES */

  /* USER CODE BEGIN RTOS_TIMERS */
  /* start timers, add new ones, ... */
  /* USER CODE END RTOS_TIMERS */

  /* USER CODE BEGIN RTOS_QUEUES */
  creatingThreads = true;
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
  creatingThreads = false;
  runtimeFault.missingStatus = statusTaskHandle == NULL;
  runtimeFault.missingGps = gpsTaskHandle == NULL;
  if (!motionTaskHandle)
    Runtime_Fatal(FAULT_MOTION_TASK, 0);
  if (!environmentTaskHandle)
    Runtime_Fatal(FAULT_ENVIRONMENT_TASK, 0);
  if (!telemetryTaskHandle)
    Runtime_Fatal(FAULT_TELEMETRY_TASK, 0);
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
#if SLOPE_STACK_DIAGNOSTICS
        stackMargins.heapFree = xPortGetFreeHeapSize();
        stackMargins.heapMinimum = xPortGetMinimumEverFreeHeapSize();
        stackMargins.status = osThreadGetStackSpace(statusTaskHandle);
        stackMargins.motion = osThreadGetStackSpace(motionTaskHandle);
        stackMargins.environment = osThreadGetStackSpace(environmentTaskHandle);
        stackMargins.gps = gpsTaskHandle ? osThreadGetStackSpace(gpsTaskHandle) : 0;
        stackMargins.telemetry = osThreadGetStackSpace(telemetryTaskHandle);
#endif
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
  bool resetI2c = false;

  for (;;)
  {
    if (resetI2c)
    {
      HAL_StatusTypeDef status = I2C1_RecoverPeripheral();
      if (status != HAL_OK)
      {
        Motion_Interrupt(MOT_FLAG_I2C_FAULT);
        Motion_LogFault("I2C recovery failed", status);
        osDelay(MOTION_RETRY_TICKS);
        continue;
      }
    }

    motionStats.configureAttempts++;
    if (Motion_Configure() != HAL_OK)
    {
      resetI2c = true;
      osDelay(MOTION_RETRY_TICKS);
      continue;
    }

    resetI2c = false;
    bool announce = true;
    unsigned int readFailures = 0;
    unsigned int missingInterrupts = 0;

    for (;;)
    {
      uint32_t flags = osThreadFlagsWait(MOTION_DATA_READY, osFlagsWaitAny, MOTION_WAIT_TICKS);
      bool timedOut = flags == osFlagsErrorTimeout;
      if (!timedOut && (flags & osFlagsError))
      {
        Motion_Interrupt(MOT_FLAG_OVERRUN);
        Motion_LogFault("INT1 flag wait failed", HAL_ERROR);
        break;
      }

      if (timedOut)
      {
        motionStats.timeouts++;
        Motion_Interrupt(MOT_FLAG_OVERRUN);
      }
      else
        missingInterrupts = 0;

      /* A timeout read can release a DATA_READY line held high after a bad read. */
      HAL_StatusTypeDef status = ADXL345_ReadXYZ(&acc);
      if (status != HAL_OK)
      {
        motionStats.readErrors++;
        Motion_Interrupt(MOT_FLAG_I2C_FAULT);
        Motion_LogFault("XYZ read failed", status);
        if (++readFailures >= MAX_I2C_FAILURES)
        {
          resetI2c = true;
          break;
        }
        continue;
      }

      readFailures = 0;
      if (timedOut)
      {
        if (++missingInterrupts >= MAX_MISSING_INTERRUPTS)
        {
          Motion_LogFault("INT1 missing despite successful reads", HAL_OK);
          break;
        }
        continue;
      }

      Motion_Process(&acc);
      if (announce)
      {
        announce = false;
        static const uint8_t message[] = "[AXI] INT1 sampling active\r\n";
        HAL_UART_Transmit(&huart1, message, sizeof(message) - 1U, 100);
      }
    }

    osDelay(MOTION_RETRY_TICKS);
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
  const uint32_t samplePeriod = pdMS_TO_TICKS(100);
  const uint32_t rainPeriod = pdMS_TO_TICKS(1000);
  const uint32_t slowPeriod = pdMS_TO_TICKS(5000);
  uint32_t sampleTick = osKernelGetTickCount();
  uint32_t lastRainTick = sampleTick - rainPeriod;
  uint32_t lastSlowTick = sampleTick;
  uint32_t soilSum = 0;
  uint32_t soilSamples = 0;
  EnvironmentSnapshot_t snapshot = {0};

  for (;;)
  {
    uint32_t now = osKernelGetTickCount();
    const bool slowDue = (now - lastSlowTick) >= slowPeriod;
    const bool rainDue = (now - lastRainTick) >= rainPeriod;
    HAL_StatusTypeDef adcStatus = ReadEnvironmentAdc();
    HAL_StatusTypeDef dhtStatus = HAL_ERROR;

    if (slowDue)
    {
      lastSlowTick = now;
      snapshot.valid_mask &= (uint8_t)~(ENV_VALID_TEMP | ENV_VALID_RH | ENV_VALID_SOIL);

      if (soilSamples > 0)
      {
        snapshot.soil_raw = (uint16_t)((soilSum + soilSamples / 2U) / soilSamples);
        snapshot.valid_mask |= ENV_VALID_SOIL;
      }
      soilSum = 0;
      soilSamples = 0;

      dhtStatus = DHT22_Read(&dht22);
      if (dhtStatus == HAL_OK && dht22.valid)
      {
        snapshot.temperature = dht22.temperature;
        snapshot.humidity = dht22.humidity;
        snapshot.valid_mask |= ENV_VALID_TEMP | ENV_VALID_RH;
      }
    }

    /* A scan at the reporting boundary belongs to the next soil window. */
    if (adcStatus == HAL_OK)
    {
      soilSum += environmentAdc[1];
      ++soilSamples;
    }

    if (rainDue || slowDue)
    {
      lastRainTick = now;
      snapshot.valid_mask &= (uint8_t)~ENV_VALID_RAIN;
      if (adcStatus == HAL_OK)
      {
        snapshot.rain_raw = environmentAdc[0];
        snapshot.valid_mask |= ENV_VALID_RAIN;
      }
      snapshot.timestamp_ms = HAL_GetTick();
      SensorStore_UpdateEnvironment(&snapshot);
    }

    if (slowDue)
      LogEnvironment(&snapshot, adcStatus, dhtStatus);

    sampleTick += samplePeriod;
    if (osDelayUntil(sampleTick) != osOK)
      sampleTick = osKernelGetTickCount();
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
    // TODO: solder the module properly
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
  static char frame[SSP_MAX_FRAME_LENGTH + 1U];
  uint32_t seq = 0;
  /* Stagger publication so the 5 s environment read can finish first. */
  osDelay(pdMS_TO_TICKS(100));
  uint32_t next = osKernelGetTickCount();
  uint32_t lastSlowTick = next;
  uint8_t heartbeatFlags = 0;

  for (;;)
  {
    uint32_t now = osKernelGetTickCount();
    MotionSnapshot_t motion;
    SensorStore_GetMotion(&motion);
    if ((HAL_GetTick() - motion.timestamp_ms) > MOTION_MAX_AGE_MS)
      motion.flags &= (uint8_t)~MOT_FLAG_VALID;

    int length = SSP_EncodeMotion(frame, sizeof(frame), seq++, &motion);
    if (!SendTelemetryFrame(frame, length))
      heartbeatFlags |= SSP_HB_UART_TX_ERROR;

    if ((now - lastSlowTick) >= TELEMETRY_SLOW_TICKS)
    {
      lastSlowTick = now;
      EnvironmentSnapshot_t environment;
      SensorStore_GetEnvironment(&environment);
      if ((HAL_GetTick() - environment.timestamp_ms) > ENV_MAX_AGE_MS)
        environment.valid_mask = 0;

      length = SSP_EncodeEnvironment(frame, sizeof(frame), seq++, &environment);
      if (!SendTelemetryFrame(frame, length))
        heartbeatFlags |= SSP_HB_UART_TX_ERROR;

      length = SSP_EncodeHeartbeat(frame, sizeof(frame), seq++, HAL_GetTick(),
                                   (uint32_t)xPortGetFreeHeapSize(), heartbeatFlags);
      heartbeatFlags = SendTelemetryFrame(frame, length) ? 0U : SSP_HB_UART_TX_ERROR;
    }

    next += TELEMETRY_PERIOD_TICKS;
    if (osDelayUntil(next) != osOK)
    {
      next = osKernelGetTickCount();
      osDelay(1);
    }
  }
  /* USER CODE END StartTask05 */
}

/* Private application code --------------------------------------------------*/
/* USER CODE BEGIN Application */
static bool SendTelemetryFrame(const char *frame, int length)
{
  return length > 0 && HAL_UART_Transmit(&huart6, (const uint8_t *)frame,
                                        (uint16_t)length, 100) == HAL_OK;
}

static HAL_StatusTypeDef Motion_Configure(void)
{
  HAL_StatusTypeDef status = ADXL345_Init();
  if (status != HAL_OK)
  {
    Motion_Interrupt(MOT_FLAG_I2C_FAULT);
    Motion_LogFault("sensor init failed", status);
    return status;
  }

  osDelay(pdMS_TO_TICKS(20));
  status = ADXL345_ReadXYZ(&acc);
  if (status != HAL_OK)
  {
    Motion_Interrupt(MOT_FLAG_I2C_FAULT);
    Motion_LogFault("first XYZ read failed", status);
    return status;
  }

  /* Clear the old notification before enabling the next DATA_READY edge. */
  if (osThreadFlagsClear(MOTION_DATA_READY) & osFlagsError)
  {
    Motion_Interrupt(MOT_FLAG_OVERRUN);
    Motion_LogFault("clear INT1 flag failed", HAL_ERROR);
    return HAL_ERROR;
  }

  status = ADXL345_EnableDataReady();
  if (status != HAL_OK)
  {
    Motion_Interrupt(MOT_FLAG_I2C_FAULT);
    Motion_LogFault("interrupt setup failed", status);
  }
  return status;
}

static void Motion_LogFault(const char *step, HAL_StatusTypeDef status)
{
  unsigned long error = HAL_I2C_GetError(&hi2c1);
  int scl = HAL_GPIO_ReadPin(I2C1_Bus_GPIO_Port, I2C1_SCL_Pin);
  int sda = HAL_GPIO_ReadPin(I2C1_Bus_GPIO_Port, I2C1_SDA_Pin);
  int int1 = HAL_GPIO_ReadPin(ADXL345_INT1_GPIO_Port, ADXL345_INT1_Pin);
  char buf[112];
  snprintf(buf, sizeof(buf), "[AXI] %s (HAL %d, I2C error 0x%lX, SCL=%d SDA=%d INT1=%d)\r\n",
           step, (int)status, error, scl, sda, int1);
  HAL_UART_Transmit(&huart1, (const uint8_t *)buf, strlen(buf), 100);
}

void HAL_ADC_ConvCpltCallback(ADC_HandleTypeDef *hadc)
{
  if (hadc == &hadc1 && environmentTaskHandle != NULL)
    osThreadFlagsSet(environmentTaskHandle, ENV_ADC_DONE);
}

void HAL_ADC_ErrorCallback(ADC_HandleTypeDef *hadc)
{
  if (hadc == &hadc1 && environmentTaskHandle != NULL)
    osThreadFlagsSet(environmentTaskHandle, ENV_ADC_ERROR);
}

static HAL_StatusTypeDef ReadEnvironmentAdc(void)
{
  if (HAL_DMA_GetState(hadc1.DMA_Handle) == HAL_DMA_STATE_TIMEOUT)
  {
    HAL_StatusTypeDef status = HAL_DMA_Init(hadc1.DMA_Handle);
    if (status != HAL_OK)
      return status;
  }

  if (osThreadFlagsClear(ENV_ADC_FLAGS) & osFlagsError)
    return HAL_ERROR;

  HAL_StatusTypeDef status = HAL_ADC_Start_DMA(&hadc1, (uint32_t *)environmentAdc, 2U);
  if (status != HAL_OK)
  {
    HAL_ADC_Stop_DMA(&hadc1);
    return status;
  }

  uint32_t flags = osThreadFlagsWait(ENV_ADC_FLAGS, osFlagsWaitAny, pdMS_TO_TICKS(5));
  HAL_StatusTypeDef stopStatus = HAL_ADC_Stop_DMA(&hadc1);
  if (flags == osFlagsErrorTimeout)
    return HAL_TIMEOUT;
  if ((flags & (osFlagsError | ENV_ADC_ERROR)) || !(flags & ENV_ADC_DONE))
    return HAL_ERROR;

  return stopStatus;
}

static void LogEnvironment(const EnvironmentSnapshot_t *snapshot,
                           HAL_StatusTypeDef adcStatus, HAL_StatusTypeDef dhtStatus)
{
  char buf[112];
  if (snapshot->valid_mask & ENV_VALID_RAIN)
    snprintf(buf, sizeof(buf), "[ENV] Rain ADC %u", (unsigned int)snapshot->rain_raw);
  else
    snprintf(buf, sizeof(buf), "[ENV] Rain ADC failed (HAL %d)", (int)adcStatus);

  size_t used = strlen(buf);
  if (snapshot->valid_mask & ENV_VALID_SOIL)
    snprintf(&buf[used], sizeof(buf) - used, " | Soil ADC avg %u", (unsigned int)snapshot->soil_raw);
  else
    snprintf(&buf[used], sizeof(buf) - used, " | Soil ADC unavailable");

  used = strlen(buf);
  if (snapshot->valid_mask & ENV_VALID_TEMP)
  {
    float tempTenths = snapshot->temperature * 10.0f;
    long temperature = (long)((tempTenths < 0.0f ? -tempTenths : tempTenths) + 0.5f);
    unsigned long humidity = (unsigned long)(snapshot->humidity * 10.0f + 0.5f);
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

static void Motion_Interrupt(uint8_t fault)
{
    /* Preserve confirmed state and totals. Neither a start nor a release
       can qualify across missing evidence. Latch one snapshot per outage. */
    if (initialized || !invalidFlags)
    {
        motionStats.interruptions++;
        motionStats.discardedSamples = sample_count;
    }
    initialized = 0;
    sample_count = 0;
    sum_sq = peak_sq = 0.0f;
    vib_above_count = vib_below_count = 0;
    if ((invalidFlags & fault) != fault)
    {
        invalidFlags |= fault;
        MotionSnapshot_t invalid = {
            .flags = invalidFlags, .timestamp_ms = HAL_GetTick(),
            .vibration_events = vibration_events, .impact_events = impact_events
        };
        SensorStore_UpdateMotion(&invalid);
    }
}

static void Motion_Process(const ADXL345_Data_t *a)
{
    uint32_t now = HAL_GetTick();
    if (haveSample)
    {
        uint32_t step = now - lastSample;
        if (step > motionStats.maxGapMs)
            motionStats.maxGapMs = step;
        if (step < MOTION_MIN_STEP_MS || (initialized && step > MOTION_MAX_STEP_MS))
        {
            motionStats.timingErrors++;
            Motion_Interrupt(MOT_FLAG_OVERRUN);
            if (step < MOTION_MIN_STEP_MS)
                return; /* Suspiciously close reads may duplicate a sample. */
        }
        else if (sample_count && step > windowGap)
            windowGap = step;
    }
    haveSample = true;
    lastSample = now;
    if (!sample_count)
    {
        windowStart = now;
        windowGap = 0;
    }
    if (!initialized)
    {
        gx = a->x;
        gy = a->y;
        gz = a->z;
        initialized = 1;
    }

    gx += FILTER_ALPHA * (a->x - gx);
    gy += FILTER_ALPHA * (a->y - gy);
    gz += FILTER_ALPHA * (a->z - gz);

    float vx = a->x - gx;
    float vy = a->y - gy;
    float vz = a->z - gz;

    float mag_sq = vx*vx + vy*vy + vz*vz;

    sum_sq += mag_sq;

    if (mag_sq > peak_sq)
        peak_sq = mag_sq;

    if (++sample_count >= MOTION_WINDOW)
    {
        uint32_t span = now - windowStart;
        motionStats.lastSpanMs = span;
        motionStats.lastGapMs = windowGap;
        if (span < MOTION_MIN_SPAN_MS || span > MOTION_MAX_SPAN_MS)
        {
            motionStats.timingErrors++;
            Motion_Interrupt(MOT_FLAG_OVERRUN);
            return;
        }
        float rms = sqrtf(sum_sq / sample_count);
        float peak = sqrtf(peak_sq);

        float roll = atan2f(gy, gz) * 57.29578f;

        float pitch = atan2f(
            -gx, sqrtf(gy*gy + gz*gz)
        ) * 57.29578f;

        float crest = (rms > 0.001f)
                    ? peak / rms : 0.0f;

        Vibration_Detect(rms);
        bool impact = peak >= IMPACT_THRESHOLD;
        if (impact)
            impact_events++;

        MotionSnapshot_t snapshot = {
            .rms = rms,
            .peak = peak,
            .roll = roll,
            .pitch = pitch,
            .crest_factor = crest,
            .timestamp_ms = now,
            .vibration_events = vibration_events,
            .impact_events = impact_events,
            .flags = MOT_FLAG_VALID | (vibration_active ? MOT_FLAG_VIBRATION : 0U) |
                     (impact ? MOT_FLAG_IMPACT : 0U),
        };
        SensorStore_UpdateMotion(&snapshot);
        invalidFlags = 0;
        motionStats.valid++;

        sample_count = 0;
        sum_sq = 0;
        peak_sq = 0;
    }
}

static void Vibration_Detect(float rms)
{
    if (!vibration_active)
    {
        vib_below_count = 0;

        if (rms >= VIB_RMS_ON)
            vib_above_count++;
        else
            vib_above_count = 0;

        if (vib_above_count >= VIB_ON_WINDOWS)
        {
            vibration_active = 1;
            vibration_events++;
            vib_above_count = 0;
        }
    }
    else
    {
        vib_above_count = 0;

        if (rms <= VIB_RMS_OFF)
            vib_below_count++;
        else
            vib_below_count = 0;

        if (vib_below_count >= VIB_OFF_WINDOWS)
        {
            vibration_active = 0;
            vib_below_count = 0;
        }
    }
}
/* USER CODE END Application */

