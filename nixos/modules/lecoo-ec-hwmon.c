// SPDX-License-Identifier: GPL-2.0
/*
 * Read-only hwmon driver for Lecoo MINI PRO-AHP fan RPM telemetry.
 *
 * Verified against the board's ACPI DSDT (OperationRegion ERAX at
 * 0xFE0B0400, EC0_.FN1L/FN1H at 0x35/0x36 and EC0_.FN2L/FN2H at 0x37/0x38).
 * The firmware exposes each fan RPM as big-endian: (msb << 8) | lsb.
 * Uses the kernel's locked ec_read() API only; never writes to the EC.
 */
#include <linux/acpi.h>
#include <linux/dmi.h>
#include <linux/hwmon.h>
#include <linux/kernel.h>
#include <linux/module.h>
#include <linux/mutex.h>
#include <linux/platform_device.h>

#define DRIVER_NAME       "lecoo_ec_hwmon"
#define LECOO_EC_MVER     0x00
#define LECOO_EC_SVER     0x01
#define LECOO_EC_FAN1_MSB 0x35
#define LECOO_EC_FAN1_LSB 0x36
#define LECOO_EC_FAN2_MSB 0x37
#define LECOO_EC_FAN2_LSB 0x38

static const struct dmi_system_id lecoo_ec_dmi_table[] = {
	{
		.ident = "Lecoo MINI PRO-AHP",
		.matches = {
			DMI_EXACT_MATCH(DMI_SYS_VENDOR, "Lecoo"),
			DMI_EXACT_MATCH(DMI_PRODUCT_NAME, "MINI PRO-AHP"),
		},
	},
	{ }
};
MODULE_DEVICE_TABLE(dmi, lecoo_ec_dmi_table);

static DEFINE_MUTEX(lecoo_ec_lock);
static struct platform_device *lecoo_pdev;

static umode_t lecoo_ec_is_visible(const void *data,
				   enum hwmon_sensor_types type,
				   u32 attr, int channel)
{
	if (type == hwmon_fan && (channel == 0 || channel == 1) &&
	    (attr == hwmon_fan_input || attr == hwmon_fan_label))
		return 0444;
	return 0;
}

static int lecoo_ec_read_fan(u8 msb_reg, u8 lsb_reg, long *val)
{
	u8 hi1 = 0, lo = 0, hi2 = 0;
	int ret, attempt;
	long rpm;

	mutex_lock(&lecoo_ec_lock);
	for (attempt = 0; attempt < 3; attempt++) {
		ret = ec_read(msb_reg, &hi1);
		if (ret) {
			mutex_unlock(&lecoo_ec_lock);
			return ret;
		}
		ret = ec_read(lsb_reg, &lo);
		if (ret) {
			mutex_unlock(&lecoo_ec_lock);
			return ret;
		}
		ret = ec_read(msb_reg, &hi2);
		if (ret) {
			mutex_unlock(&lecoo_ec_lock);
			return ret;
		}
		if (hi1 == hi2) {
			mutex_unlock(&lecoo_ec_lock);
			rpm = ((long)hi1 << 8) | (long)lo;
			if (rpm == 0xFFFF)
				return -ENODATA;
			*val = rpm;
			return 0;
		}
	}
	mutex_unlock(&lecoo_ec_lock);

	return -EAGAIN;
}

static int lecoo_ec_read(struct device *dev, enum hwmon_sensor_types type,
			 u32 attr, int channel, long *val)
{
	if (type != hwmon_fan || attr != hwmon_fan_input)
		return -EOPNOTSUPP;

	switch (channel) {
	case 0:
		return lecoo_ec_read_fan(LECOO_EC_FAN1_MSB, LECOO_EC_FAN1_LSB, val);
	case 1:
		return lecoo_ec_read_fan(LECOO_EC_FAN2_MSB, LECOO_EC_FAN2_LSB, val);
	default:
		return -EOPNOTSUPP;
	}
}

static int lecoo_ec_read_string(struct device *dev,
				enum hwmon_sensor_types type,
				u32 attr, int channel, const char **str)
{
	if (type != hwmon_fan || attr != hwmon_fan_label)
		return -EOPNOTSUPP;

	switch (channel) {
	case 0:
		*str = "CPU Fan";
		return 0;
	case 1:
		*str = "System Fan";
		return 0;
	default:
		return -EOPNOTSUPP;
	}
}

static const struct hwmon_channel_info * const lecoo_ec_info[] = {
	HWMON_CHANNEL_INFO(fan,
			   HWMON_F_INPUT | HWMON_F_LABEL,
			   HWMON_F_INPUT | HWMON_F_LABEL),
	NULL
};

static const struct hwmon_ops lecoo_ec_ops = {
	.is_visible = lecoo_ec_is_visible,
	.read = lecoo_ec_read,
	.read_string = lecoo_ec_read_string,
};

static const struct hwmon_chip_info lecoo_ec_chip_info = {
	.ops = &lecoo_ec_ops,
	.info = lecoo_ec_info,
};

static int lecoo_ec_probe(struct platform_device *pdev)
{
	struct device *hwmon_dev;
	u8 maj = 0, min = 0;
	int ret;

	ret = ec_read(LECOO_EC_MVER, &maj);
	if (ret)
		return ret;
	ret = ec_read(LECOO_EC_SVER, &min);
	if (ret)
		return ret;
	dev_info(&pdev->dev, "monitoring Lecoo EC %u.%u fan1/fan2\n", maj, min);

	hwmon_dev = devm_hwmon_device_register_with_info(&pdev->dev,
							 "lecoo_ec",
							 NULL,
							 &lecoo_ec_chip_info,
							 NULL);
	return PTR_ERR_OR_ZERO(hwmon_dev);
}

static struct platform_driver lecoo_ec_driver = {
	.driver = {
		.name = DRIVER_NAME,
	},
	.probe = lecoo_ec_probe,
};

static int __init lecoo_ec_init(void)
{
	int ret;

	if (acpi_disabled || !dmi_check_system(lecoo_ec_dmi_table))
		return -ENODEV;

	ret = platform_driver_register(&lecoo_ec_driver);
	if (ret)
		return ret;

	lecoo_pdev = platform_device_register_simple(DRIVER_NAME, -1, NULL, 0);
	if (IS_ERR(lecoo_pdev)) {
		platform_driver_unregister(&lecoo_ec_driver);
		return PTR_ERR(lecoo_pdev);
	}
	if (!device_is_bound(&lecoo_pdev->dev)) {
		platform_device_unregister(lecoo_pdev);
		platform_driver_unregister(&lecoo_ec_driver);
		return -ENODEV;
	}

	return 0;
}

static void __exit lecoo_ec_exit(void)
{
	platform_device_unregister(lecoo_pdev);
	platform_driver_unregister(&lecoo_ec_driver);
}

module_init(lecoo_ec_init);
module_exit(lecoo_ec_exit);

MODULE_LICENSE("GPL");
MODULE_DESCRIPTION("Read-only fan RPM hwmon driver for Lecoo MINI PRO-AHP EC");
MODULE_AUTHOR("nixos-homestead");
