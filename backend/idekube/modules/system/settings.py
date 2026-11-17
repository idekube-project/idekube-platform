from idekube.core.settings import Section


class PlatformSettings(Section):
    name = "platform"
    title = "Platform"

    external_url: str = ""
    """Public URL of the web UI, e.g. https://idekube.example.org. Needed for
    single sign-on callbacks and to send visitors of a workspace to sign in."""
    site_name: str = "IDEKube"
    announcement: str = ""
    """Shown on the sign-in page."""
