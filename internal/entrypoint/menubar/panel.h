#include <stdint.h>

typedef struct {
    double x, y, width, height;
} YapnesiaRect;

typedef struct {
    YapnesiaRect notch, left, right;
} YapnesiaNotchLayout;

typedef struct {
    uint32_t id;
    int notched;
} YapnesiaWidgetDisplay;

typedef struct {
    uint32_t display, restore;
    int notched;
} YapnesiaWidgetPlacement;

typedef struct {
    const char *group, *period, *reset;
    double remaining;
    int known;
} YapnesiaQuotaDetail;

typedef struct {
    const char *mark, *resetCredits;
    int start, count, stale;
} YapnesiaQuotaSection;

typedef struct {
    const char *mark, *period;
    double remaining;
    int stale, activityOnly;
} YapnesiaQuotaWing;

typedef struct {
    const char *mark, *title, *number;
    double fill;
} YapnesiaSessionRate;

typedef struct {
    const char *mark, *number;
} YapnesiaUsageTotal;

int yapnesia_quota_panel_prepare(void);
void yapnesia_quota_panel_register_brand(const char *mark, const char *name, const char *logoSVG);
void yapnesia_quota_panel_run(void);
void yapnesia_quota_panel_update(YapnesiaQuotaWing left, YapnesiaQuotaWing right,
                            const YapnesiaQuotaSection *sections, int count,
                            const YapnesiaQuotaDetail *details, const char *budget, int idle);
void yapnesia_quota_panel_update_usage(const YapnesiaSessionRate *rows, int count,
                                  const YapnesiaUsageTotal *totals, int providerCount, int failed);
void yapnesia_quota_panel_stop(void);
