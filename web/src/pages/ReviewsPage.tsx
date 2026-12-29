import React, { useState } from "react";
import type { Repository } from "@/api/client";
import { Segmented } from "@/components/Page";
import { QueuePage } from "@/pages/QueuePage";
import { WorkbenchPage } from "@/pages/WorkbenchPage";

interface ReviewsPageProps {
  workspace: string;
  repositories: Repository[];
  canReview: boolean;
  initialTab?: "queue" | "patch";
  onOpenSnapshot: (snapshotId: string, repoFullName: string) => void;
  onPrefetchDesk?: () => void;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
}

/** Combined Reviews destination: risk-ranked queue plus "Try a patch" (absorbs Workbench). */
export function ReviewsPage({
  workspace,
  repositories,
  canReview,
  initialTab = "queue",
  onOpenSnapshot,
  onPrefetchDesk,
  onNotify,
}: ReviewsPageProps): React.ReactElement {
  const [tab, setTab] = useState<"queue" | "patch">(initialTab);

  return (
    <div className="flex flex-col gap-4" data-testid="reviews-page">
      <div className="flex items-center justify-end">
        <Segmented
          label="Reviews section"
          value={tab}
          onChange={(v) => setTab(v as "queue" | "patch")}
          options={[
            { value: "queue", label: "Queue", testId: "reviews-tab-queue" },
            ...(canReview ? [{ value: "patch", label: "Try a patch", testId: "reviews-tab-patch" }] : []),
          ]}
        />
      </div>

      {tab === "queue" ? (
        <QueuePage
          workspace={workspace}
          repositories={repositories}
          canReview={canReview}
          onOpenSnapshot={onOpenSnapshot}
          onPrefetchDesk={onPrefetchDesk}
          onNotify={onNotify}
        />
      ) : (
        <WorkbenchPage onNotify={onNotify} />
      )}
    </div>
  );
}
