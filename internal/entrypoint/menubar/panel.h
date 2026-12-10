#include <stdint.h>

typedef struct {
    double x, y, width, height;
} AssRect;

typedef struct {
    AssRect notch, left, right;
} AssNotchLayout;

typedef struct {
    uint32_t id;
    int notched;
} AssWidgetDisplay;

typedef struct {
    uint32_t display, restore;
    int notched;
} AssWidgetPlacement;

typedef struct {
    const char *group, *period, *reset;
    double remaining;
    int known;
} AssQuotaDetail;

typedef struct {
    const char *mark, *resetCredits;
    int start, count, stale;
} AssQuotaSection;

typedef struct {
    const char *mark, *period;
    double remaining;
    int stale, activityOnly;
} AssQuotaWing;

typedef struct {
    const char *mark, *title, *number;
    double fill;
} AssSessionRate;

typedef struct {
    const char *mark, *number;
} AssUsageTotal;

int ass_quota_panel_prepare(void);
void ass_quota_panel_register_brand(const char *mark, const char *name, const char *logoSVG);
void ass_quota_panel_run(void);
void ass_quota_panel_update(AssQuotaWing left, AssQuotaWing right,
                            const AssQuotaSection *sections, int count,
                            const AssQuotaDetail *details, const char *budget, int idle);
void ass_quota_panel_update_usage(const AssSessionRate *rows, int count,
                                  const AssUsageTotal *totals, int providerCount, int failed);
void ass_quota_panel_stop(void);
