import { useLingui } from "@lingui/react/macro"
import { memo, useEffect, useMemo } from "react"
import { FooterRepoLink } from "@/components/footer-repo-link"
import ProxmoxTable from "@/components/proxmox-table/proxmox-table"

export default memo(() => {
	const { t } = useLingui()

	useEffect(() => {
		document.title = `${t`Proxmox Guests`} / Beszel`
	}, [t])

	return useMemo(
		() => (
			<>
				<ProxmoxTable />
				<FooterRepoLink />
			</>
		),
		[]
	)
})
